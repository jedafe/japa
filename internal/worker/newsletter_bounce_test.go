package worker

import (
	"context"
	"testing"

	"github.com/hibiken/asynq"
)

func TestReadBounceIMAPConfigUnset(t *testing.T) {
	t.Setenv("JC_BOUNCE_IMAP_HOST", "")

	if cfg := readBounceIMAPConfig(); cfg != nil {
		t.Error("config must be nil when JC_BOUNCE_IMAP_HOST is unset")
	}
}

func TestReadBounceIMAPConfigDefaults(t *testing.T) {
	t.Setenv("JC_BOUNCE_IMAP_HOST", "imap.japa.test")
	t.Setenv("JC_BOUNCE_IMAP_PORT", "")
	t.Setenv("JC_BOUNCE_IMAP_MAILBOX", "")
	t.Setenv("JC_BOUNCE_IMAP_TLS", "")
	t.Setenv("JC_BOUNCE_IMAP_BATCH", "")

	cfg := readBounceIMAPConfig()
	if cfg == nil {
		t.Fatal("config nil")
	}

	if cfg.port != "993" || cfg.mailbox != "INBOX" || !cfg.tls || cfg.batch != 200 {
		t.Errorf("defaults wrong: %+v", cfg)
	}
}

const dsnMessage = "From: MAILER-DAEMON@mta.example\r\n" +
	"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b1\"\r\n" +
	"\r\n" +
	"--b1\r\n" +
	"Content-Type: text/plain; charset=us-ascii\r\n" +
	"\r\n" +
	"This is a delivery status notification.\r\n" +
	"\r\n" +
	"--b1\r\n" +
	"Content-Type: message/delivery-status\r\n" +
	"\r\n" +
	"Reporting-MTA: dns; mta.example\r\n" +
	"\r\n" +
	"Final-Recipient: rfc822;Gone@Example.com\r\n" +
	"Action: failed\r\n" +
	"Status: 5.1.1\r\n" +
	"\r\n" +
	"Final-Recipient: rfc822;deferred@example.com\r\n" +
	"Action: delayed\r\n" +
	"Status: 4.4.1\r\n" +
	"\r\n" +
	"--b1--\r\n"

func TestParseBounceEventsDSN(t *testing.T) {
	t.Parallel()

	events := parseBounceEvents([]byte(dsnMessage))
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1 (soft bounce must be ignored): %+v", len(events), events)
	}

	if events[0].email != "gone@example.com" || events[0].kind != "bounced" {
		t.Errorf("event = %+v, want gone@example.com bounced", events[0])
	}
}

const arfMessage = "From: fbl@isp.example\r\n" +
	"Content-Type: multipart/report; report-type=feedback-report; boundary=\"b2\"\r\n" +
	"\r\n" +
	"--b2\r\n" +
	"Content-Type: text/plain\r\n" +
	"\r\n" +
	"Complaint.\r\n" +
	"\r\n" +
	"--b2\r\n" +
	"Content-Type: message/feedback-report\r\n" +
	"\r\n" +
	"Feedback-Type: abuse\r\n" +
	"Original-Rcpt-To: victim@example.com\r\n" +
	"\r\n" +
	"--b2--\r\n"

// dsnForRecipient builds a minimal DSN message for one recipient with a
// given action/status pair — the classification matrix shares the shape.
func dsnForRecipient(addr, action, status string) string {
	statusLine := ""
	if status != "" {
		statusLine = "Status: " + status + "\r\n"
	}
	return "From: MAILER-DAEMON@mta.example\r\n" +
		"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b9\"\r\n" +
		"\r\n" +
		"--b9\r\n" +
		"Content-Type: message/delivery-status\r\n" +
		"\r\n" +
		"Reporting-MTA: dns; mta.example\r\n" +
		"\r\n" +
		"Final-Recipient: rfc822;" + addr + "\r\n" +
		"Action: " + action + "\r\n" +
		statusLine +
		"\r\n" +
		"--b9--\r\n"
}

func TestBounceSuppressionTaxonomy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  string
		action  string
		want    string // "bounced" | "infra"
		comment string
	}{
		{"user unknown", "5.1.1", "failed", "bounced", "canonical recipient failure"},
		{"bad destination host", "5.1.2", "failed", "bounced", "address class"},
		{"mailbox disabled", "5.2.1", "failed", "bounced", "mailbox class"},
		{"mailbox undefined-other", "5.2.0", "failed", "bounced", "mailbox class"},
		{"mailbox full", "5.2.2", "failed", "infra", "recipient-temporary, must not suppress"},
		{"stalwart generic perm-fail", "5.0.0", "failed", "infra", "December 2026 mass-bounce regression"},
		{"routing failure", "5.4.4", "failed", "infra", "network/routing class"},
		{"policy rejection", "5.7.1", "failed", "infra", "sender-side reputation — recipient innocent"},
		{"protocol error", "5.5.2", "failed", "infra", "protocol class"},
		{"bare failed no status", "", "failed", "infra", "unparseable evidence must not suppress"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			events := parseBounceEvents([]byte(dsnForRecipient("rcpt@example.com", tc.action, tc.status)))
			if len(events) != 1 {
				t.Fatalf("%s: events = %d, want 1: %+v", tc.comment, len(events), events)
			}
			if events[0].kind != tc.want {
				t.Errorf("%s: kind = %q, want %q (status %q)", tc.comment, events[0].kind, tc.want, tc.status)
			}
		})
	}
}

func TestSuppressibleBounceStatus(t *testing.T) {
	t.Parallel()

	for status, want := range map[string]bool{
		"5.1.1": true, "5.1.0": true, "5.1.8": true,
		"5.2.0": true, "5.2.1": true,
		"5.2.2": false, "5.2.3": false,
		"5.0.0": false, "5.3.0": false, "5.4.4": false,
		"5.5.0": false, "5.6.0": false, "5.7.1": false,
		"4.1.1": false, "": false,
	} {
		if got := suppressibleBounceStatus(status); got != want {
			t.Errorf("suppressibleBounceStatus(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestParseBounceEventsARF(t *testing.T) {
	t.Parallel()

	events := parseBounceEvents([]byte(arfMessage))
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(events), events)
	}

	if events[0].email != "victim@example.com" || events[0].kind != "complained" {
		t.Errorf("event = %+v, want victim@example.com complained", events[0])
	}
}

func TestParseBounceEventsXFailedRecipients(t *testing.T) {
	t.Parallel()

	raw := "From: bounce@mta.example\r\n" +
		"X-Failed-Recipients: a@example.com, B@Example.com, Mail Daemon <c@example.com>\r\n" +
		"\r\nbody\r\n"

	events := parseBounceEvents([]byte(raw))
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3: %+v", len(events), events)
	}

	for _, ev := range events {
		if ev.kind != "bounced" {
			t.Errorf("kind = %q, want bounced", ev.kind)
		}
	}

	if events[1].email != "b@example.com" {
		t.Errorf("address not normalized: %q", events[1].email)
	}

	if events[2].email != "c@example.com" {
		t.Errorf("display-name address not normalized: %q", events[2].email)
	}
}

func TestBounceAddr(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"rfc822;user@x.com":           "user@x.com",
		" user@x.com ":                "user@x.com",
		"Display Name <user@x.com>":   "user@x.com",
		"<user@x.com>":                "user@x.com",
		"rfc822; User Name <u@x.com>": "u@x.com",
		"":                            "",
		"garbage-no-at":               "garbage-no-at", // filtered later by add()
	}

	for in, want := range cases {
		if got := bounceAddr(in); got != want {
			t.Errorf("bounceAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseBounceEventsDedupes(t *testing.T) {
	t.Parallel()

	raw := "From: bounce@mta.example\r\n" +
		"X-Failed-Recipients: dup@example.com\r\n" +
		"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b3\"\r\n" +
		"\r\n" +
		"--b3\r\n" +
		"Content-Type: message/delivery-status\r\n" +
		"\r\n" +
		"Reporting-MTA: dns; mta\r\n" +
		"\r\n" +
		"Final-Recipient: rfc822;dup@example.com\r\n" +
		"Action: failed\r\n" +
		"Status: 5.0.0\r\n" +
		"\r\n" +
		"--b3--\r\n"

	events := parseBounceEvents([]byte(raw))
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1 (dedup): %+v", len(events), events)
	}

	// Ordering matters as much as dedupe: the DSN carries 5.0.0 (an
	// infrastructure-class verdict) while X-Failed-Recipients asserts
	// failure blindly. The delivery-status evidence must win — the header
	// is a fallback, not an override (§62 suppression taxonomy).
	if events[0].kind != "infra" {
		t.Errorf("kind = %q, want infra — delivery-status evidence must outrank X-Failed-Recipients", events[0].kind)
	}
}

func TestParseBounceEventsGarbage(t *testing.T) {
	t.Parallel()

	if got := parseBounceEvents(nil); got != nil {
		t.Errorf("nil input: got %v", got)
	}

	if got := parseBounceEvents([]byte("not a message")); got != nil {
		t.Errorf("garbage input: got %v", got)
	}
}

func TestParseBounceEventsOriginalRecipientFallback(t *testing.T) {
	t.Parallel()

	raw := "From: bounce@mta.example\r\n" +
		"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b4\"\r\n" +
		"\r\n" +
		"--b4\r\n" +
		"Content-Type: message/delivery-status\r\n" +
		"\r\n" +
		"\r\n" + // leading blank line — first NON-empty block is per-message
		"Reporting-MTA: dns; mta\r\n" +
		"\r\n" +
		"Original-Recipient: rfc822;gone@example.com\r\n" +
		"Action: failed\r\n" +
		"Status: 5.1.1\r\n" +
		"\r\n" +
		"--b4--\r\n"

	events := parseBounceEvents([]byte(raw))
	if len(events) != 1 || events[0].email != "gone@example.com" || events[0].kind != "bounced" {
		t.Fatalf("events = %+v, want gone@example.com bounced via Original-Recipient", events)
	}
}

func TestParseBounceEventsNestedMultipart(t *testing.T) {
	t.Parallel()

	// A relay can wrap the report inside multipart/mixed — the parser
	// must recurse to find the delivery-status part.
	raw := "From: relay@example\r\n" +
		"Content-Type: multipart/mixed; boundary=\"outer\"\r\n" +
		"\r\n" +
		"--outer\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"See attached report.\r\n" +
		"\r\n" +
		"--outer\r\n" +
		"Content-Type: multipart/report; report-type=delivery-status; boundary=\"inner\"\r\n" +
		"\r\n" +
		"--inner\r\n" +
		"Content-Type: message/delivery-status\r\n" +
		"\r\n" +
		"Reporting-MTA: dns; relay.example\r\n" +
		"\r\n" +
		"Final-Recipient: rfc822;nested@example.com\r\n" +
		"Action: failed\r\n" +
		"Status: 5.1.1\r\n" +
		"\r\n" +
		"--inner--\r\n" +
		"\r\n" +
		"--outer--\r\n"

	events := parseBounceEvents([]byte(raw))
	if len(events) != 1 || events[0].email != "nested@example.com" || events[0].kind != "bounced" {
		t.Fatalf("nested DSN not parsed: %+v", events)
	}
}

func TestParseFeedbackReportNonAbuseIgnored(t *testing.T) {
	t.Parallel()

	raw := "From: fbl@isp.example\r\n" +
		"Content-Type: multipart/report; report-type=feedback-report; boundary=\"b5\"\r\n" +
		"\r\n" +
		"--b5\r\n" +
		"Content-Type: message/feedback-report\r\n" +
		"\r\n" +
		"Feedback-Type: virus\r\n" +
		"Original-Rcpt-To: victim@example.com\r\n" +
		"\r\n" +
		"--b5--\r\n"

	if events := parseBounceEvents([]byte(raw)); len(events) != 0 {
		t.Fatalf("virus report must not suppress, got %+v", events)
	}
}

func TestHandleNewsletterPollBouncesNoDB(t *testing.T) {
	old := dbPool
	dbPool = nil
	t.Cleanup(func() { dbPool = old })

	// Two runs must both no-op cleanly — the handler is safe to retry.
	task := asynq.NewTask(TypeNewsletterPollBounces, nil)

	for i := 0; i < 2; i++ {
		if err := HandleNewsletterPollBounces(context.Background(), task); err != nil {
			t.Fatalf("run %d returned error: %v", i, err)
		}
	}
}
