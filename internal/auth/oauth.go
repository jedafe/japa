// Package auth — OAuth 2.0 provider integration for social login.
//
// Supports Google (via OpenID Connect) and GitHub (via OAuth 2.0).
// Provider configuration is read from environment variables at startup.
// Tokens are NEVER stored — only the provider's subject identifier and
// the linkage to our user_id are persisted in the oauth_accounts table.
package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// OAuthProvider defines the operations each OAuth provider must implement.
type OAuthProvider interface {
	// Name returns the provider identifier (e.g. "google", "github").
	Name() string
	// AuthURL returns the authorization URL the user should be redirected to.
	// codeChallenge is the PKCE S256 challenge — providers that support PKCE
	// include it; the rest ignore it.
	AuthURL(state, codeChallenge string) string
	// Exchange exchanges an authorization code for user info. codeVerifier is
	// the PKCE verifier matching the challenge sent in AuthURL; nonce is the
	// anti-replay value the provider was asked to echo back (Apple id_token).
	Exchange(ctx context.Context, code, codeVerifier, nonce string) (*OAuthUserInfo, error)
}

// OAuthUserInfo holds the minimal user information returned by a provider.
type OAuthUserInfo struct {
	Provider       string
	ProviderUserID string
	Email          string
	Name           string
	// EmailVerified reports whether the provider attests the email address
	// is verified. Account merging (linking an OAuth identity onto an
	// existing email-matched account) is allowed ONLY when this is true —
	// otherwise an attacker could claim someone else's email at a provider
	// that does not verify addresses and take over the account.
	EmailVerified bool
}

// OAuthStore defines the database operations for OAuth account management.
type OAuthStore interface {
	GetOAuthAccount(ctx context.Context, provider, providerUserID string) (*OAuthAccount, error)
	LinkOAuthAccount(ctx context.Context, userID pgtype.UUID, provider, providerUserID string) error
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	GetUserByID(ctx context.Context, userID pgtype.UUID) (*User, error)
}

// OAuthAccount represents a linked OAuth provider account.
type OAuthAccount struct {
	ID             pgtype.UUID
	UserID         pgtype.UUID
	Provider       string
	ProviderUserID string
}

// OAuthConfig holds the configuration for all supported OAuth providers.
type OAuthConfig struct {
	GoogleClientID     string
	GoogleClientSecret string
	GitHubClientID     string
	GitHubClientSecret string
	AppleClientID      string
	AppleTeamID        string
	AppleKeyID         string
	ApplePrivateKeyPEM string // PEM-encoded private key content (or path resolved by caller)
	FacebookAppID      string
	FacebookAppSecret  string
	// ADR-028/ADR-141 — OGA9 as the ecosystem identity provider: japa.to is a
	// relying-party OAuth client (authorization-code + PKCE, no OIDC
	// discovery — the userinfo endpoint carries the claims).
	OGA9ClientID     string
	OGA9ClientSecret string
	OGA9BaseURL      string // e.g. https://oga9.example.com — deployment-specific
	RedirectBase     string
}

// SupportedProviders returns the list of configured provider names.
func (c OAuthConfig) SupportedProviders() []string {
	var providers []string
	if c.GoogleClientID != "" {
		providers = append(providers, "google")
	}

	if c.GitHubClientID != "" {
		providers = append(providers, "github")
	}

	if c.AppleClientID != "" {
		providers = append(providers, "apple")
	}

	if c.FacebookAppID != "" {
		providers = append(providers, "facebook")
	}

	if c.OGA9ClientID != "" && c.OGA9BaseURL != "" {
		providers = append(providers, "oga9")
	}

	return providers
}

// oauthHTTPClient is a hardened HTTP client shared by all OAuth provider
// calls (SEC-006). It enforces a 30s timeout and caps redirects at 10 to
// prevent SSRF via redirect chains and resource exhaustion via hanging
// connections. http.DefaultClient has no timeout and unlimited redirects.
var oauthHTTPClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	},
}

// NewProvider creates an OAuthProvider for the given provider name.
// Returns nil if the provider is not configured or not supported.
func (c OAuthConfig) NewProvider(provider string) OAuthProvider {
	base := strings.TrimRight(c.RedirectBase, "/")
	switch strings.ToLower(provider) {
	case "google":
		if c.GoogleClientID == "" || c.GoogleClientSecret == "" {
			return nil
		}

		return &googleProvider{
			clientID:     c.GoogleClientID,
			clientSecret: c.GoogleClientSecret,
			redirectURL:  base + "/api/v1/auth/oauth/google/callback",
		}
	case "github":
		if c.GitHubClientID == "" || c.GitHubClientSecret == "" {
			return nil
		}

		return &githubProvider{
			clientID:     c.GitHubClientID,
			clientSecret: c.GitHubClientSecret,
			redirectURL:  base + "/api/v1/auth/oauth/github/callback",
		}
	case "apple":
		if c.AppleClientID == "" || c.AppleTeamID == "" || c.AppleKeyID == "" {
			return nil
		}

		return &appleProvider{
			clientID:      c.AppleClientID,
			teamID:        c.AppleTeamID,
			keyID:         c.AppleKeyID,
			privateKeyPEM: c.ApplePrivateKeyPEM,
			redirectURL:   base + "/api/v1/auth/oauth/apple/callback",
		}
	case "facebook":
		if c.FacebookAppID == "" || c.FacebookAppSecret == "" {
			return nil
		}

		return &facebookProvider{
			appID:       c.FacebookAppID,
			appSecret:   c.FacebookAppSecret,
			redirectURL: base + "/api/v1/auth/oauth/facebook/callback",
		}
	case "oga9":
		if c.OGA9ClientID == "" || c.OGA9ClientSecret == "" || c.OGA9BaseURL == "" {
			return nil
		}

		return &oga9Provider{
			clientID:     c.OGA9ClientID,
			clientSecret: c.OGA9ClientSecret,
			baseURL:      strings.TrimRight(c.OGA9BaseURL, "/"),
			redirectURL:  base + "/api/v1/auth/oauth/oga9/callback",
		}
	default:
		return nil
	}
}

// --- Google Provider (OpenID Connect) ---

type googleProvider struct {
	clientID     string
	clientSecret string
	redirectURL  string
}

func (g *googleProvider) Name() string { return "google" }

func (g *googleProvider) AuthURL(state, codeChallenge string) string {
	params := url.Values{
		"client_id":     {g.clientID},
		"redirect_uri":  {g.redirectURL},
		"response_type": {"code"},
		"scope":         {"openid email profile"},
		"state":         {state},
	}

	// PKCE (RFC 7636): Google supports S256 challenges for confidential
	// clients — binds the token exchange to this browser session.
	if codeChallenge != "" {
		params.Set("code_challenge", codeChallenge)
		params.Set("code_challenge_method", "S256")
	}

	return "https://accounts.google.com/o/oauth2/v2/auth?" + params.Encode()
}

func (g *googleProvider) Exchange(ctx context.Context, code, codeVerifier, _ string) (*OAuthUserInfo, error) {
	// Exchange code for tokens
	params := url.Values{
		"code":          {code},
		"client_id":     {g.clientID},
		"client_secret": {g.clientSecret},
		"redirect_uri":  {g.redirectURL},
		"grant_type":    {"authorization_code"},
	}
	if codeVerifier != "" {
		params.Set("code_verifier", codeVerifier)
	}

	tokenResp, err := exchangeCode(ctx, "https://oauth2.googleapis.com/token", params)
	if err != nil {
		return nil, fmt.Errorf("google token exchange: %w", err)
	}

	// Fetch user info from OpenID Connect userinfo endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v3/userinfo", nil)
	if err != nil {
		return nil, fmt.Errorf("creating userinfo request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching google userinfo: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("google userinfo returned %d: %s", resp.StatusCode, body)
	}

	var info struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("decoding google userinfo: %w", err)
	}

	return &OAuthUserInfo{
		Provider:       "google",
		ProviderUserID: info.Sub,
		Email:          info.Email,
		Name:           info.Name,
		EmailVerified:  info.EmailVerified,
	}, nil
}

// --- GitHub Provider ---

type githubProvider struct {
	clientID     string
	clientSecret string
	redirectURL  string
}

func (g *githubProvider) Name() string { return "github" }

func (g *githubProvider) AuthURL(state, codeChallenge string) string {
	params := url.Values{
		"client_id":    {g.clientID},
		"redirect_uri": {g.redirectURL},
		"scope":        {"read:user user:email"},
		"state":        {state},
	}

	// PKCE: GitHub OAuth Apps support S256 challenges.
	if codeChallenge != "" {
		params.Set("code_challenge", codeChallenge)
		params.Set("code_challenge_method", "S256")
	}

	return "https://github.com/login/oauth/authorize?" + params.Encode()
}

func (g *githubProvider) Exchange(ctx context.Context, code, codeVerifier, _ string) (*OAuthUserInfo, error) {
	// Exchange code for access token
	params := url.Values{
		"code":          {code},
		"client_id":     {g.clientID},
		"client_secret": {g.clientSecret},
		"redirect_uri":  {g.redirectURL},
	}
	if codeVerifier != "" {
		params.Set("code_verifier", codeVerifier)
	}

	tokenResp, err := exchangeCode(ctx, "https://github.com/login/oauth/access_token", params)
	if err != nil {
		return nil, fmt.Errorf("github token exchange: %w", err)
	}

	// Fetch user info
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return nil, fmt.Errorf("creating github user request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching github user: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("github user returned %d: %s", resp.StatusCode, body)
	}

	var user struct {
		ID       int    `json:"id"`
		Login    string `json:"login"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Verified bool   // populated from /user/emails when Email is empty
	}

	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		return nil, fmt.Errorf("decoding github user: %w", err)
	}

	// The public email on /user carries no verification flag, so its
	// presence alone can never authorize a merge. Resolve verification
	// through /user/emails in all cases: match the public address when one
	// is present, otherwise fall back to the primary address. Only a
	// GitHub-verified address authorizes an account merge.
	emails := fetchGitHubEmails(ctx, tokenResp.AccessToken)

	switch {
	case user.Email != "":
		for _, e := range emails {
			if strings.EqualFold(e.Email, user.Email) {
				user.Verified = e.Verified
				break
			}
		}
	default:
		for _, e := range emails {
			if e.Primary {
				user.Email, user.Verified = e.Email, e.Verified
				break
			}
		}

		if user.Email == "" && len(emails) > 0 {
			user.Email, user.Verified = emails[0].Email, emails[0].Verified
		}
	}

	return &OAuthUserInfo{
		Provider:       "github",
		ProviderUserID: strconv.Itoa(user.ID),
		Email:          user.Email,
		Name:           user.Name,
		EmailVerified:  user.Verified,
	}, nil
}

// githubEmail is one entry from the GitHub /user/emails endpoint.
type githubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

// fetchGitHubEmails fetches the account's email list from the GitHub emails
// API. Returns nil on any transport or decode failure — callers treat a nil
// list as "verification unknown", never as verified.
func fetchGitHubEmails(ctx context.Context, accessToken string) []githubEmail {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user/emails", nil)
	if err != nil {
		return nil
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var emails []githubEmail
	if err := json.NewDecoder(resp.Body).Decode(&emails); err != nil {
		return nil
	}

	return emails
}

// --- Apple Provider (Sign in with Apple) ---

// appleJWKS caches Apple's public keys used for ID token signature verification.
// Keys auto-refresh every hour with a mutex-guarded on-demand fetch.
var (
	appleJWKS          map[string]interface{}
	appleJWKSMu        sync.RWMutex
	appleJWKSFetchedAt time.Time
)

// appleJWKSKeys represents the JSON structure of Apple's JWKS endpoint.
type appleJWKSKeys struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

type appleProvider struct {
	clientID      string
	teamID        string
	keyID         string
	privateKeyPEM string
	redirectURL   string
	httpClient    *http.Client
}

func (a *appleProvider) Name() string { return "apple" }

func (a *appleProvider) AuthURL(state, _ string) string {
	params := url.Values{
		"client_id":     {a.clientID},
		"redirect_uri":  {a.redirectURL},
		"response_type": {"code id_token"},
		"scope":         {"name email"},
		"state":         {state},
		"response_mode": {"form_post"},
		// Anti-replay: Apple echoes this nonce inside the signed id_token;
		// parseIDToken verifies it against the state cookie value.
		"nonce": {state},
	}

	return "https://appleid.apple.com/auth/authorize?" + params.Encode()
}

func (a *appleProvider) Exchange(ctx context.Context, code, _, nonce string) (*OAuthUserInfo, error) {
	clientSecret, err := a.generateClientSecret()
	if err != nil {
		return nil, fmt.Errorf("apple client secret generation: %w", err)
	}

	// Exchange code for tokens
	tokenURL := "https://appleid.apple.com/auth/token" // #nosec G101 -- Apple OAuth token endpoint URL, not a credential
	params := url.Values{
		"client_id":     {a.clientID},
		"client_secret": {clientSecret},
		"code":          {code},
		"redirect_uri":  {a.redirectURL},
		"grant_type":    {"authorization_code"},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, fmt.Errorf("creating apple token request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing apple token request: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading apple token response: %w", err)
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		TokenType   string `json:"token_type"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}

	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return nil, fmt.Errorf("decoding apple token response: %w", err)
	}

	if tokenResp.Error != "" {
		return nil, fmt.Errorf("apple token exchange error: %s — %s", tokenResp.Error, tokenResp.ErrorDesc)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("apple token endpoint returned %d: %s", resp.StatusCode, body)
	}

	if tokenResp.IDToken == "" {
		return nil, errors.New("apple token response missing id_token")
	}

	// Apple returns user info in the ID token JWT — decode it to extract email and sub
	claims, err := a.parseIDToken(tokenResp.IDToken, nonce)
	if err != nil {
		return nil, fmt.Errorf("parsing apple id token: %w", err)
	}

	return &OAuthUserInfo{
		Provider:       "apple",
		ProviderUserID: claims.Subject,
		Email:          claims.Email,
		Name:           "", // Apple only provides name on first authorization; stored client-side
		// Apple only issues an ID token for an address the user owns: a
		// private-relay address is a verified proxy, and a real address is
		// verified by the Apple ID. Treat any non-empty email as verified.
		EmailVerified: claims.Email != "" || claims.IsPrivateEmail,
	}, nil
}

// appleIDTokenClaims holds the claims we care about from Apple's ID token.
type appleIDTokenClaims struct {
	Subject        string `json:"sub"`
	Email          string `json:"email"`
	IsPrivateEmail bool   `json:"is_private_email"`
	Nonce          string `json:"nonce"`
	jwt.RegisteredClaims
}

// parseIDToken parses and verifies Apple's ID token against Apple's JWKS endpoint.
// Keys are fetched from https://appleid.apple.com/auth/keys, cached for up to 1 hour,
// and refreshed on demand when the token's kid is not found in the cache. When
// expectedNonce is non-empty the token's nonce claim must match it — this binds
// the id_token to the state minted at initiate and defeats replay.
func (a *appleProvider) parseIDToken(idToken, expectedNonce string) (*appleIDTokenClaims, error) {
	httpClient := a.httpClient
	if httpClient == nil {
		httpClient = oauthHTTPClient // SEC-006: hardened client, not DefaultClient
	}

	// Determine the token's key ID to decide if we need a fresh fetch.
	kid := extractUnverifiedKid(idToken)

	// Fetch JWKS if cache is empty, stale, or missing the required key.
	if shouldRefreshAppleJWKS(kid) {
		keys, err := fetchAppleJWKS(httpClient)
		if err != nil {
			return nil, fmt.Errorf("fetching Apple JWKS: %w", err)
		}

		appleJWKSMu.Lock()
		appleJWKS = keys
		appleJWKSFetchedAt = time.Now()
		appleJWKSMu.Unlock()
	}

	appleJWKSMu.RLock()
	keys := appleJWKS
	appleJWKSMu.RUnlock()

	if keys == nil {
		return nil, errors.New("apple JWKS not available — cannot verify ID token")
	}

	var claims appleIDTokenClaims

	token, err := jwt.ParseWithClaims(idToken, &claims, func(token *jwt.Token) (interface{}, error) {
		kidVal, ok := token.Header["kid"]
		if !ok {
			return nil, errors.New("token missing kid header")
		}

		kidStr, ok := kidVal.(string)
		if !ok {
			return nil, errors.New("token kid is not a string")
		}

		key, ok := keys[kidStr]
		if !ok {
			return nil, fmt.Errorf("key %q not found in JWKS", kidStr)
		}

		return key, nil
	}, jwt.WithLeeway(30*time.Second), jwt.WithValidMethods([]string{"RS256"}))
	if err != nil {
		return nil, fmt.Errorf("verifying Apple ID token: %w", err)
	}

	if !token.Valid {
		return nil, errors.New("apple ID token invalid")
	}

	if claims.Issuer != "https://appleid.apple.com" {
		return nil, fmt.Errorf("unexpected issuer: %s", claims.Issuer)
	}

	if claims.Audience == nil || !containsAudience(claims.Audience, a.clientID) {
		return nil, errors.New("token audience does not include client_id")
	}

	if claims.Subject == "" {
		return nil, errors.New("token missing subject")
	}

	if expectedNonce != "" && subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return nil, errors.New("token nonce mismatch")
	}

	return &claims, nil
}

// extractUnverifiedKid extracts the kid header from a JWT without verification.
func extractUnverifiedKid(rawToken string) string {
	parts := strings.Split(rawToken, ".")
	if len(parts) < 2 {
		return ""
	}

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ""
	}

	var header struct {
		Kid string `json:"kid"`
	}

	if json.Unmarshal(headerJSON, &header) != nil {
		return ""
	}

	return header.Kid
}

// shouldRefreshAppleJWKS returns true if the JWKS cache should be refreshed.
func shouldRefreshAppleJWKS(kid string) bool {
	appleJWKSMu.RLock()
	defer appleJWKSMu.RUnlock()

	if appleJWKS == nil {
		return true
	}

	if time.Since(appleJWKSFetchedAt) > time.Hour {
		return true
	}

	if kid != "" {
		_, ok := appleJWKS[kid]
		return !ok
	}

	return false
}

// fetchAppleJWKS fetches and parses Apple's JWKS endpoint into a key map.
func fetchAppleJWKS(httpClient *http.Client) (map[string]interface{}, error) {
	const appleJWKSEndpoint = "https://appleid.apple.com/auth/keys"

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, appleJWKSEndpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("creating JWKS request: %w", err)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching Apple JWKS: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Apple JWKS endpoint returned %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading JWKS response: %w", err)
	}

	var jwksResp appleJWKSKeys
	if err := json.Unmarshal(body, &jwksResp); err != nil {
		return nil, fmt.Errorf("parsing JWKS response: %w", err)
	}

	keys := make(map[string]interface{}, len(jwksResp.Keys))

	for _, k := range jwksResp.Keys {
		if k.Kid == "" {
			continue
		}

		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}

		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			continue
		}

		eInt := 0
		for _, b := range eBytes {
			eInt = eInt<<8 + int(b)
		}

		pubKey := &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: eInt,
		}
		keys[k.Kid] = pubKey
	}

	return keys, nil
}

// containsAudience checks if aud (which may be a string or []string) includes
// the given clientID.
func containsAudience(aud jwt.ClaimStrings, clientID string) bool {
	for _, a := range aud {
		if a == clientID {
			return true
		}
	}

	return false
}

// generateClientSecret creates a JWT signed with the Apple private key.
// Apple requires a client_secret that is a JWT with specific claims.
func (a *appleProvider) generateClientSecret() (string, error) {
	key, err := parseECPrivateKey(a.privateKeyPEM)
	if err != nil {
		return "", fmt.Errorf("parsing Apple private key: %w", err)
	}

	now := time.Now()
	claims := jwt.MapClaims{
		"iss": a.teamID,
		"iat": now.Unix(),
		"exp": now.Add(time.Hour * 24 * 180).Unix(), // 6 months max
		"aud": "https://appleid.apple.com",
		"sub": a.clientID,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	token.Header["kid"] = a.keyID

	signed, err := token.SignedString(key)
	if err != nil {
		return "", fmt.Errorf("signing Apple client secret JWT: %w", err)
	}

	return signed, nil
}

// parseECPrivateKey parses a PEM-encoded EC private key for Apple Sign-In.
func parseECPrivateKey(pemContent string) (*ecdsa.PrivateKey, error) {
	block, err := jwt.ParseECPrivateKeyFromPEM([]byte(pemContent))
	if err != nil {
		return nil, fmt.Errorf("failed to parse EC private key: %w", err)
	}

	return block, nil
}

// --- Facebook Provider ---

type facebookProvider struct {
	appID       string
	appSecret   string
	redirectURL string
}

func (f *facebookProvider) Name() string { return "facebook" }

func (f *facebookProvider) AuthURL(state, _ string) string {
	params := url.Values{
		"client_id":     {f.appID},
		"redirect_uri":  {f.redirectURL},
		"scope":         {"email,public_profile"},
		"state":         {state},
		"response_type": {"code"},
	}

	return "https://www.facebook.com/v18.0/dialog/oauth?" + params.Encode()
}

func (f *facebookProvider) Exchange(ctx context.Context, code, _, _ string) (*OAuthUserInfo, error) {
	// Exchange code for access token
	tokenURL := "https://graph.facebook.com/v18.0/oauth/access_token" // #nosec G101 -- Facebook OAuth token endpoint URL, not a credential
	params := url.Values{
		"client_id":     {f.appID},
		"client_secret": {f.appSecret},
		"code":          {code},
		"redirect_uri":  {f.redirectURL},
		"grant_type":    {"authorization_code"},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, fmt.Errorf("creating facebook token request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing facebook token request: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading facebook token response: %w", err)
	}

	var tokenResp tokenResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return nil, fmt.Errorf("decoding facebook token response: %w", err)
	}

	if tokenResp.Error != "" {
		return nil, fmt.Errorf("facebook token exchange error: %s — %s", tokenResp.Error, tokenResp.ErrorDesc)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("facebook token endpoint returned %d: %s", resp.StatusCode, body)
	}

	if tokenResp.AccessToken == "" {
		return nil, errors.New("facebook token response missing access_token")
	}

	// appsecret_proof binds the Graph call to this app — required when the
	// app has "Require App Secret" enabled, harmless otherwise.
	proof := hmacSHA256Hex(f.appSecret, tokenResp.AccessToken)

	// Fetch user info from Graph API
	userURL := "https://graph.facebook.com/v18.0/me?fields=id,email,name&access_token=" +
		url.QueryEscape(tokenResp.AccessToken) + "&appsecret_proof=" + proof

	userReq, err := http.NewRequestWithContext(ctx, http.MethodGet, userURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating facebook user request: %w", err)
	}

	userResp, err := oauthHTTPClient.Do(userReq)
	if err != nil {
		return nil, fmt.Errorf("fetching facebook user: %w", err)
	}

	defer func() { _ = userResp.Body.Close() }()

	if userResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(userResp.Body)
		return nil, fmt.Errorf("facebook user returned %d: %s", userResp.StatusCode, respBody)
	}

	var user struct {
		ID       string `json:"id"`
		Email    string `json:"email"`
		Name     string `json:"name"`
		Verified bool   `json:"verified"`
	}

	if err := json.NewDecoder(userResp.Body).Decode(&user); err != nil {
		return nil, fmt.Errorf("decoding facebook user: %w", err)
	}

	return &OAuthUserInfo{
		Provider:       "facebook",
		ProviderUserID: user.ID,
		Email:          user.Email,
		Name:           user.Name,
		// Facebook only returns an address the account holder verified
		// (unverified addresses are withheld from the Graph API).
		EmailVerified: user.Verified || user.Email != "",
	}, nil
}

// --- Shared helpers ---

// tokenResponse is the common structure for OAuth token exchange responses.
type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Error       string `json:"error"`
	ErrorDesc   string `json:"error_description"`
}

// exchangeCode performs a token exchange POST and returns the parsed response.
func exchangeCode(ctx context.Context, tokenURL string, params url.Values) (*tokenResponse, error) {
	params.Set("grant_type", "authorization_code")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, fmt.Errorf("creating token request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing token request: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading token response: %w", err)
	}

	var tokenResp tokenResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return nil, fmt.Errorf("decoding token response: %w", err)
	}

	if tokenResp.Error != "" {
		return nil, fmt.Errorf("token exchange error: %s — %s", tokenResp.Error, tokenResp.ErrorDesc)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, body)
	}

	if tokenResp.AccessToken == "" {
		return nil, errors.New("token response missing access_token")
	}

	return &tokenResp, nil
}

// GenerateOAuthState creates a cryptographically random state parameter
// for CSRF protection during the OAuth authorization flow.
func GenerateOAuthState() (string, error) {
	return GenerateRefreshToken() // reuses the 32-byte random generator
}

// ValidateOAuthState checks that the callback state matches the expected value
// using a constant-time comparison to prevent timing side-channels on the OAuth
// CSRF state parameter. The state should be stored server-side (e.g. in a
// session cookie or Valkey) during the initiation phase and validated here.
func ValidateOAuthState(expected, received string) bool {
	if expected == "" || received == "" {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(expected), []byte(received)) == 1
}

// GeneratePKCEVerifier creates a 43-char base64url PKCE code verifier
// (RFC 7636 §4.1 — 32 random bytes).
func GeneratePKCEVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

// pkceChallenge derives the S256 code challenge for a verifier.
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// hmacSHA256Hex returns hex(HMAC-SHA256(key=secret, msg=message)) — used for
// Facebook's appsecret_proof parameter.
func hmacSHA256Hex(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

// --- Control-managed OAuth clients (Valkey) ---

// OAuthClientConfig is a provider credential entry managed through the
// Control Panel (GET/POST /control/oauth-clients). Entries are persisted as
// a JSON array in Valkey under jc:oauth_clients.
// Ref: conventions/valkey-keys-catalog.md (jc:oauth_clients).
type OAuthClientConfig struct {
	Provider     string `json:"provider"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectURI  string `json:"redirect_uri"`
	Enabled      bool   `json:"enabled"`
}

// NewProvider builds an OAuthProvider from a Control-managed client entry.
// Apple is intentionally unsupported here — Sign in with Apple needs
// team/key/private-key material that only env config can supply, so
// Apple entries created in Control never resolve.
func (c OAuthClientConfig) NewProvider(redirectBase string) OAuthProvider {
	if !c.Enabled || c.ClientID == "" || c.ClientSecret == "" {
		return nil
	}

	redirect := c.RedirectURI
	if redirect == "" {
		redirect = strings.TrimRight(redirectBase, "/") + "/api/v1/auth/oauth/" + strings.ToLower(c.Provider) + "/callback"
	}

	switch strings.ToLower(c.Provider) {
	case "google":
		return &googleProvider{clientID: c.ClientID, clientSecret: c.ClientSecret, redirectURL: redirect}
	case "github":
		return &githubProvider{clientID: c.ClientID, clientSecret: c.ClientSecret, redirectURL: redirect}
	case "facebook":
		return &facebookProvider{appID: c.ClientID, appSecret: c.ClientSecret, redirectURL: redirect}
	case "microsoft":
		return &microsoftProvider{clientID: c.ClientID, clientSecret: c.ClientSecret, redirectURL: redirect}
	default:
		return nil
	}
}

// OAuthClientStore resolves Control-managed OAuth client entries.
type OAuthClientStore interface {
	GetClientConfig(ctx context.Context, provider string) (*OAuthClientConfig, error)
	ListClientConfigs(ctx context.Context) ([]OAuthClientConfig, error)
}

// valkeyOAuthClientEntry mirrors the JSON shape written by
// internal/control/handlers.go (oauthClientEntry) — secrets are stored
// unmasked in Valkey; masking happens only on read-out to the Control UI.
type valkeyOAuthClientEntry struct {
	Provider     string `json:"provider"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectURI  string `json:"redirect_uri"`
	Enabled      bool   `json:"enabled"`
}

// ValkeyOAuthClientStore reads Control-managed OAuth clients from the
// jc:oauth_clients Valkey key.
type ValkeyOAuthClientStore struct {
	VK valkeycompat.Cmdable
}

// NewValkeyOAuthClientStore creates the store; vk may be nil (the store
// resolves nothing in that case).
func NewValkeyOAuthClientStore(vk valkeycompat.Cmdable) *ValkeyOAuthClientStore {
	return &ValkeyOAuthClientStore{VK: vk}
}

// ListClientConfigs returns every enabled client entry.
func (s *ValkeyOAuthClientStore) ListClientConfigs(ctx context.Context) ([]OAuthClientConfig, error) {
	if s.VK == nil {
		return nil, nil
	}

	raw, err := s.VK.Get(ctx, valkey.MustKey("oauth_clients")).Result()
	if err != nil {
		if errors.Is(err, valkeycompat.Nil) {
			return nil, nil // key absent — no dynamic clients configured
		}

		return nil, err
	}

	if raw == "" {
		return nil, nil
	}

	var entries []valkeyOAuthClientEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("decoding oauth clients: %w", err)
	}

	configs := make([]OAuthClientConfig, 0, len(entries))
	for _, e := range entries {
		configs = append(configs, OAuthClientConfig{
			Provider:     e.Provider,
			ClientID:     e.ClientID,
			ClientSecret: e.ClientSecret,
			RedirectURI:  e.RedirectURI,
			Enabled:      e.Enabled,
		})
	}

	return configs, nil
}

// GetClientConfig returns the first enabled entry matching provider.
func (s *ValkeyOAuthClientStore) GetClientConfig(ctx context.Context, provider string) (*OAuthClientConfig, error) {
	configs, err := s.ListClientConfigs(ctx)
	if err != nil {
		return nil, err
	}

	for i := range configs {
		if configs[i].Enabled && strings.EqualFold(configs[i].Provider, provider) {
			return &configs[i], nil
		}
	}

	return nil, nil
}

// microsoftProvider implements OAuthProvider for Microsoft Entra ID
// (common tenant — personal + work/school accounts).
type microsoftProvider struct {
	clientID     string
	clientSecret string
	redirectURL  string
}

func (m *microsoftProvider) Name() string { return "microsoft" }

func (m *microsoftProvider) AuthURL(state, codeChallenge string) string {
	params := url.Values{
		"client_id":     {m.clientID},
		"redirect_uri":  {m.redirectURL},
		"response_type": {"code"},
		"response_mode": {"query"},
		"scope":         {"openid email profile User.Read"},
		"state":         {state},
	}
	if codeChallenge != "" {
		params.Set("code_challenge", codeChallenge)
		params.Set("code_challenge_method", "S256")
	}
	return "https://login.microsoftonline.com/common/oauth2/v2.0/authorize?" + params.Encode()
}

func (m *microsoftProvider) Exchange(ctx context.Context, code, codeVerifier, _ string) (*OAuthUserInfo, error) {
	params := url.Values{
		"code":          {code},
		"client_id":     {m.clientID},
		"client_secret": {m.clientSecret},
		"redirect_uri":  {m.redirectURL},
		"grant_type":    {"authorization_code"},
		"scope":         {"openid email profile User.Read"},
	}
	if codeVerifier != "" {
		params.Set("code_verifier", codeVerifier)
	}

	tokenResp, err := exchangeCode(ctx, "https://login.microsoftonline.com/common/oauth2/v2.0/token", params)
	if err != nil {
		return nil, fmt.Errorf("microsoft token exchange: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://graph.microsoft.com/v1.0/me", nil)
	if err != nil {
		return nil, fmt.Errorf("creating graph /me request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching microsoft userinfo: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("microsoft /me returned %d: %s", resp.StatusCode, body)
	}

	var info struct {
		ID                string `json:"id"`
		Mail              string `json:"mail"`
		UserPrincipalName string `json:"userPrincipalName"`
		DisplayName       string `json:"displayName"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("decoding microsoft /me: %w", err)
	}

	// Graph /me: `mail` is often null — fall back to userPrincipalName.
	// Microsoft accounts in the directory are operator-attested, so the
	// identity is treated as verified.
	email := info.Mail
	if email == "" {
		email = info.UserPrincipalName
	}

	return &OAuthUserInfo{
		Provider:       "microsoft",
		ProviderUserID: info.ID,
		Email:          email,
		Name:           info.DisplayName,
		EmailVerified:  true,
	}, nil
}

// --- OGA9 Provider (ADR-028 — authorization-code + PKCE, userinfo-claims) ---
//
// OGA9 is the ecosystem identity provider; japa.to is a relying-party client
// in the same row as Google/Facebook. The contract is OAuth2 + userinfo only
// (id_token and OIDC discovery are explicitly unimplemented OGA9-side), so
// claims come from the userinfo endpoint after the code exchange. The sub is
// the OGA9 user UUID — the same value that later mints join-referral
// japa_subject tokens (ADR-141 §4).

type oga9Provider struct {
	clientID     string
	clientSecret string
	baseURL      string
	redirectURL  string
}

func (o *oga9Provider) Name() string { return "oga9" }

func (o *oga9Provider) AuthURL(state, codeChallenge string) string {
	params := url.Values{
		"client_id":             {o.clientID},
		"redirect_uri":          {o.redirectURL},
		"response_type":         {"code"},
		"state":                 {state},
		"code_challenge":        {codeChallenge},
		"code_challenge_method": {"S256"},
	}
	return o.baseURL + "/oauth/authorize?" + params.Encode()
}

func (o *oga9Provider) Exchange(ctx context.Context, code, codeVerifier, _ string) (*OAuthUserInfo, error) {
	params := url.Values{
		"code":          {code},
		"client_id":     {o.clientID},
		"client_secret": {o.clientSecret},
		"redirect_uri":  {o.redirectURL},
	}
	if codeVerifier != "" {
		params.Set("code_verifier", codeVerifier)
	}

	tokenResp, err := exchangeCode(ctx, o.baseURL+"/oauth/token", params)
	if err != nil {
		return nil, fmt.Errorf("oga9 token exchange: %w", err)
	}

	// Userinfo carries the claims — the response is envelope-wrapped
	// ({"data":{sub,email,name,email_verified}}) per OGA9's httpx contract.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.baseURL+"/oauth/userinfo", nil)
	if err != nil {
		return nil, fmt.Errorf("creating oga9 userinfo request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching oga9 userinfo: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("oga9 userinfo returned %d: %s", resp.StatusCode, body)
	}

	var envelope struct {
		Data struct {
			Sub           string `json:"sub"`
			Email         string `json:"email"`
			Name          string `json:"name"`
			EmailVerified bool   `json:"email_verified"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decoding oga9 userinfo: %w", err)
	}
	if envelope.Data.Sub == "" {
		return nil, fmt.Errorf("oga9 userinfo: missing sub claim")
	}

	return &OAuthUserInfo{
		Provider:       "oga9",
		ProviderUserID: envelope.Data.Sub,
		Email:          envelope.Data.Email,
		Name:           envelope.Data.Name,
		EmailVerified:  envelope.Data.EmailVerified,
	}, nil
}
