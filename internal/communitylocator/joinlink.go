// Package communitylocator — joinlink.go implements the ADR-141 §4 join flow:
// server-side minting of OGA9 join-referral tokens. The pairing secret never
// leaves the server; members receive a deep link carrying a short-lived
// signed token that proves their OGA9-linked identity to the org's
// application intake.
//
// Token contract (verified against oga9 internal/integrations verifyReferral):
//
//	base64url(json{japa_subject, exp}) + "." + base64url(hmac-sha256)
//
// The signature is computed over the base64url payload string — not the raw
// JSON — keyed with the target org's pairing secret. OGA9 rejects tokens
// minted for another org, expired tokens, and subject claims without tokens.
//
// Deep-link caveat: OGA9's public portal UI is not yet built (only the API
// surface exists). The link shape below follows the portal route contract
// documented in ADR-141; until the portal ships, the minted token is the
// verified artifact and the link is forward-compatible.
//
// Ref: japaconnect-engineering/adr/ADR-141-oga9-community-locator-integration.md
package communitylocator

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// JoinLinkTTL is the referral token lifetime — minutes, per ADR-141 §4: the
// token is a handoff credential, not a session.
const JoinLinkTTL = 10 * time.Minute

// JoinLinkResult is what the join endpoint returns.
type JoinLinkResult struct {
	URL            string `json:"url"`
	IdentityProven bool   `json:"identity_proven"`
}

// OAuthAccountLookup resolves whether a user carries an OGA9 identity link —
// wired to the auth oauth_accounts table at the server boundary. Returns the
// OGA9 sub (the provider user id) or empty.
type OAuthAccountLookup func(ctx context.Context, userID pgtype.UUID, provider string) (string, error)

// MintJoinLink builds the member's join deep link for an OGA9-synced org.
// oga9Sub empty means the member carries no OGA9 identity — they receive the
// plain link, which per OGA9's contract lands a plain application (normal,
// not degraded). pairing resolution failing closed means no token is ever
// minted for an unpaired org.
func (s *SyncService) MintJoinLink(ctx context.Context, org syncedOrgRow, oga9Sub string, oga9BaseURL string) (*JoinLinkResult, error) {
	base := strings.TrimRight(oga9BaseURL, "/")
	if base == "" {
		return nil, fmt.Errorf("oga9 base url not configured")
	}
	portal := fmt.Sprintf("%s/orgs/%s/apply", base, url.PathEscape(org.Oga9Slug))

	if oga9Sub == "" {
		return &JoinLinkResult{URL: portal, IdentityProven: false}, nil
	}

	secret, err := s.resolver(ctx, org.PairingCredentialRef)
	if err != nil || secret == "" {
		// Unpaired or unresolvable — degrade to the plain link rather than
		// blocking the join entirely (ADR-141 §4.2).
		return &JoinLinkResult{URL: portal, IdentityProven: false}, nil
	}

	token, err := mintReferralToken(oga9Sub, secret, time.Now().Add(JoinLinkTTL).Unix())
	if err != nil {
		return nil, err
	}
	return &JoinLinkResult{
		URL:            portal + "?referral_token=" + url.QueryEscape(token),
		IdentityProven: true,
	}, nil
}

// mintReferralToken signs the referral — the signature input is the base64url
// payload string exactly as transmitted, matching OGA9's verification.
func mintReferralToken(subject, secret string, exp int64) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"japa_subject": subject,
		"exp":          exp,
	})
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sigB64, nil
}
