package email

import (
	"strings"
	"testing"
)

func TestBuildRFC822PlainTextSinglePart(t *testing.T) {
	t.Parallel()

	msg := string(buildRFC822("f@x.com", "t@x.com", "hi", EmailRequest{
		Body: "hello",
	}))

	if !strings.Contains(msg, "Content-Type: text/plain; charset=UTF-8") {
		t.Fatalf("missing plain content type:\n%s", msg)
	}

	if strings.Contains(msg, "multipart/alternative") {
		t.Fatalf("plain request must stay single-part:\n%s", msg)
	}
}

func TestBuildRFC822HTMLCarriesTextAlternative(t *testing.T) {
	t.Parallel()

	msg := string(buildRFC822("f@x.com", "t@x.com", "hi", EmailRequest{
		IsHTML: true,
		Body:   `<p>Hi Ada,</p><p><a href="https://x.com/v">Verify</a></p>`,
	}))

	if !strings.Contains(msg, "Content-Type: multipart/alternative; boundary=") {
		t.Fatalf("HTML message must be multipart/alternative:\n%s", msg)
	}

	textIdx := strings.Index(msg, "Content-Type: text/plain; charset=UTF-8")
	htmlIdx := strings.Index(msg, "Content-Type: text/html; charset=UTF-8")

	if textIdx < 0 || htmlIdx < 0 {
		t.Fatalf("missing alternative parts:\n%s", msg)
	}

	// RFC 2046 §5.1.4: plain part precedes HTML part so readers pick the
	// last type they can render.
	if textIdx > htmlIdx {
		t.Fatalf("text/plain must precede text/html:\n%s", msg)
	}

	// The derived text part carries readable content, not markup.
	if !strings.Contains(msg, "Verify <https://x.com/v>") {
		t.Fatalf("derived text part missing link destination:\n%s", msg)
	}
}

func TestBuildRFC822PrefersExplicitTextBody(t *testing.T) {
	t.Parallel()

	msg := string(buildRFC822("f@x.com", "t@x.com", "hi", EmailRequest{
		IsHTML:   true,
		Body:     `<p>ignored for text</p>`,
		TextBody: "explicit text part",
	}))

	if !strings.Contains(msg, "explicit text part") {
		t.Fatalf("explicit TextBody not used:\n%s", msg)
	}

	if strings.Contains(msg, "ignored for text") && !strings.Contains(msg, "<p>ignored for text</p>") {
		t.Fatalf("unexpected content:\n%s", msg)
	}
}

func TestParseAddressRepresentations(t *testing.T) {
	t.Parallel()

	parsed, err := parseAddress("JapaConnect <noreply@japa.to>")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	// Header form preserves the display name.
	if parsed.String() != `"JapaConnect" <noreply@japa.to>` {
		t.Fatalf("String() = %q", parsed.String())
	}

	// Envelope form is the bare mailbox.
	if parsed.Address != "noreply@japa.to" {
		t.Fatalf("Address = %q", parsed.Address)
	}

	// A bare address renders identically in both forms — no regression for
	// existing configs without a display name.
	parsed, err = parseAddress("noreply@japa.to")
	if err != nil {
		t.Fatalf("parse bare: %v", err)
	}

	if headerAddress(parsed) != "noreply@japa.to" {
		t.Fatalf("bare headerAddress() = %q", headerAddress(parsed))
	}

	if _, err := parseAddress("not an address"); err == nil {
		t.Fatal("invalid address must error")
	}
}

func TestEncodeSubjectHeaderASCIIUnchanged(t *testing.T) {
	t.Parallel()

	if got := EncodeSubjectHeader("Reset your password"); got != "Reset your password" {
		t.Fatalf("ASCII subject must pass through untouched, got %q", got)
	}
}

func TestEncodeSubjectHeaderNonASCIIEncoded(t *testing.T) {
	t.Parallel()

	got := EncodeSubjectHeader("Comments on \"Café culture\"")

	if got == "Comments on \"Café culture\"" {
		t.Fatalf("non-ASCII subject must be RFC 2047 encoded, got raw %q", got)
	}

	if !strings.HasPrefix(got, "Comments on =?utf-8?q?") && !strings.Contains(got, "=?utf-8?") {
		t.Fatalf("expected encoded-word markup, got %q", got)
	}
}

func TestEncodeSubjectHeaderStripsCRLF(t *testing.T) {
	t.Parallel()

	got := EncodeSubjectHeader("hi\r\nBcc: attacker@example.com")

	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("CRLF must be stripped (CWE-113), got %q", got)
	}
}

func TestBuildRFC822HTMLPartsQuotedPrintable(t *testing.T) {
	t.Parallel()

	msg := string(buildRFC822("f@x.com", "t@x.com", "hi", EmailRequest{
		IsHTML: true,
		Body:   `<p>Olá — naïve façade</p>`,
	}))

	if strings.Contains(msg, "Content-Transfer-Encoding: 8bit") {
		t.Fatalf("8bit transfer encoding must be gone:\n%s", msg)
	}

	if !strings.Contains(msg, "Content-Transfer-Encoding: quoted-printable") {
		t.Fatalf("expected quoted-printable CTE:\n%s", msg)
	}

	// QP encodes non-ASCII bytes as =XX — raw UTF-8 must not appear in
	// the emitted part.
	if strings.Contains(msg, "Olá") {
		t.Fatalf("raw non-ASCII bytes must be QP-encoded:\n%s", msg)
	}

	if !strings.Contains(msg, "Ol=C3=A1") {
		t.Fatalf("expected QP-encoded UTF-8 (Ol=C3=A1), missing:\n%s", msg)
	}
}

func TestBuildRFC822NonASCIISubjectEncoded(t *testing.T) {
	t.Parallel()

	msg := string(buildRFC822("f@x.com", "t@x.com", "Big news 🎉", EmailRequest{
		Body: "hello",
	}))

	subjectLine := ""

	for line := range strings.Lines(msg) {
		if strings.HasPrefix(line, "Subject: ") {
			subjectLine = line
			break
		}
	}

	if strings.Contains(subjectLine, "🎉") {
		t.Fatalf("raw emoji must not appear in the Subject header: %q", subjectLine)
	}

	if !strings.Contains(subjectLine, "=?utf-8?") {
		t.Fatalf("expected RFC 2047 encoded-word in Subject, got %q", subjectLine)
	}
}
