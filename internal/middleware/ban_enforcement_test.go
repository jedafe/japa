package middleware

import "testing"

// The §22 appeal channel: a banned/suspended user keeps exactly the paths
// needed to submit an appeal and converse on its linked staff ticket —
// and nothing else. In particular, opening a NEW non-appeal ticket is not
// part of the channel (appeal tickets are created server-side).
func TestIsBanExemptPath(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		// Session bootstrap exact matches.
		{"GET", "/api/v1/me", true},
		{"GET", "/api/v1/csrf", true},
		{"POST", "/api/v1/auth/refresh", true},
		{"POST", "/api/v1/auth/logout", true},
		// Appeal submission + readback.
		{"POST", "/api/v1/appeals", true},
		{"GET", "/api/v1/me/appeals", true},
		{"GET", "/api/v1/me/appeals/eligible", true},
		// Ticket read + conversation on existing threads.
		{"GET", "/api/v1/me/tickets", true},
		{"GET", "/api/v1/me/tickets/abc", true},
		{"POST", "/api/v1/me/tickets/abc/comments", true},
		{"POST", "/api/v1/me/tickets/abc/attachments", true},
		// NOT exempt: opening a brand-new ticket is outside the appeal channel.
		{"POST", "/api/v1/me/tickets", false},
		// Everything else stays blocked.
		{"GET", "/api/v1/me/content", false},
		{"GET", "/api/v1/me/notifications", false},
		{"POST", "/api/v1/content", false},
		{"GET", "/api/v1/feed", false},
	}
	for _, c := range cases {
		if got := isBanExemptPath(c.method, c.path); got != c.want {
			t.Errorf("isBanExemptPath(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
