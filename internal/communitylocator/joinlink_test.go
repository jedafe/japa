package communitylocator

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestMintReferralToken_RoundTrip reproduces OGA9's verifyReferral algorithm
// exactly (oga9 internal/integrations) and confirms minted tokens pass it:
// payload parses, japa_subject surfaces, exp is future, and the HMAC over the
// base64 payload string — not the raw JSON — matches.
func TestMintReferralToken_RoundTrip(t *testing.T) {
	secret := "org-pairing-secret"
	subject := "oga9-user-uuid"
	exp := time.Now().Add(JoinLinkTTL).Unix()

	token, err := mintReferralToken(subject, secret, exp)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}

	// --- replicate verifyReferral ---
	dot := strings.LastIndexByte(token, '.')
	if dot <= 0 {
		t.Fatal("no signature separator")
	}
	payloadB64, sigB64 := token[:dot], token[dot+1:]
	payloadRaw, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		t.Fatalf("payload decode: %v", err)
	}
	var claims struct {
		Subject string `json:"japa_subject"`
		Exp     int64  `json:"exp"`
	}
	if err := json.Unmarshal(payloadRaw, &claims); err != nil {
		t.Fatalf("claims parse: %v", err)
	}
	if claims.Subject != subject {
		t.Errorf("subject = %q", claims.Subject)
	}
	if claims.Exp != exp || time.Now().Unix() > claims.Exp {
		t.Errorf("exp = %d", claims.Exp)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payloadB64))
	if !hmac.Equal([]byte(base64.RawURLEncoding.EncodeToString(mac.Sum(nil))), []byte(sigB64)) {
		t.Error("signature does not verify — token would be rejected OGA9-side")
	}

	// Wrong secret must NOT verify (org-scoping invariant).
	mac2 := hmac.New(sha256.New, []byte("other-org-secret"))
	mac2.Write([]byte(payloadB64))
	if hmac.Equal([]byte(base64.RawURLEncoding.EncodeToString(mac2.Sum(nil))), []byte(sigB64)) {
		t.Error("token verifies under a foreign secret")
	}
}

// TestMintJoinLink_PlainFallback: members without an OGA9 identity receive the
// plain deep link — no token, no error, never degraded.
func TestMintJoinLink_PlainFallback(t *testing.T) {
	svc := &SyncService{}
	org := syncedOrgRow{Oga9Slug: "lagos-hikers", PairingCredentialRef: "enc:v1:whatever"}
	res, err := svc.MintJoinLink(t.Context(), org, "", "https://oga9.example.com/")
	if err != nil {
		t.Fatalf("plain join: %v", err)
	}
	if res.IdentityProven {
		t.Error("identity must not be proven for unlink members")
	}
	if res.URL != "https://oga9.example.com/orgs/lagos-hikers/apply" {
		t.Errorf("url = %q", res.URL)
	}
	if strings.Contains(res.URL, "referral_token") {
		t.Error("plain link must not carry a token")
	}
}
