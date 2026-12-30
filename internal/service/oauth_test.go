//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

//go:build !ee

package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"

	"ragflow/internal/server/config"
)

// resetOIDCCaches clears the package-level discovery and JWKS caches. They are
// keyed by URL with a 1h TTL, and an httptest server can reuse a just-closed
// port, so a stale key set would otherwise leak between tests.
func resetOIDCCaches(t *testing.T) {
	t.Helper()
	// Reset the package-level discovery/JWKS caches: they are keyed by URL with a
	// 1h TTL, and an httptest server can reuse a just-closed port, so a stale key
	// set (same testKID, different RSA key) would otherwise leak between tests and
	// make verification flaky.
	oidcMetaMu.Lock()
	oidcMetaCache = map[string]*cachedMetadata{}
	oidcMetaMu.Unlock()
	jwksMu.Lock()
	jwksCache = map[string]*cachedJWKS{}
	jwksMu.Unlock()

}

const (
	testClientID     = "duku-client-123"
	testClientSecret = "duku-secret-abc"
	testKID          = "duku-test-key-1"
)

// mockIdP is a minimal but spec-faithful OpenID Connect provider for tests:
// discovery + JWKS + token + userinfo, with an RSA signing key whose public
// half is published via JWKS. The signing key and claims are injectable so
// individual tests can forge adversarial ID tokens.
type mockIdP struct {
	ts         *httptest.Server
	baseURL    string
	issuer     string          // advertised issuer; defaults to baseURL (see issuerValue)
	signKey    *rsa.PrivateKey // key the JWKS advertises
	idTokClaim jwt.MapClaims   // claims minted into the id_token by /token
	userinfo   map[string]any  // body returned by /userinfo

	authMethods []string      // advertised token_endpoint_auth_methods_supported; nil omits the field
	omitKID     bool          // mint id_tokens without a kid header
	jwksFail    bool          // answer /jwks with 503
	jwksDelay   time.Duration // delay before answering /jwks
	omitJWKSURI bool          // leave jwks_uri out of discovery
	jwksHits    atomic.Int32
	tokenAuth   string // how the last /token call authenticated: "basic" or "post"
}

// issuerValue is the issuer the IdP advertises in discovery AND stamps into the
// id_token's `iss`. Defaults to baseURL; a test may set a different value (e.g.
// baseURL+"/") to reproduce the real-world case where the discovered issuer
// differs from the configured discovery URL.
func (m *mockIdP) issuerValue() string {
	if m.issuer != "" {
		return m.issuer
	}
	return m.baseURL
}

func newMockIdP(t *testing.T) *mockIdP {
	t.Helper()
	m := &mockIdP{signKey: newTestKey(t)}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		jwksURI := m.baseURL + "/jwks"
		if m.omitJWKSURI {
			jwksURI = ""
		}
		writeJSON(w, map[string]any{
			"issuer":                                m.issuerValue(),
			"authorization_endpoint":                m.baseURL + "/authorize",
			"token_endpoint":                        m.baseURL + "/token",
			"userinfo_endpoint":                     m.baseURL + "/userinfo",
			"jwks_uri":                              jwksURI,
			"id_token_signing_alg_values_supported": []string{"RS256", "HS256", "none"},
			"token_endpoint_auth_methods_supported": m.authMethods,
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		m.jwksHits.Add(1)
		time.Sleep(m.jwksDelay)
		if m.jwksFail {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key:       &m.signKey.PublicKey,
			KeyID:     testKID,
			Algorithm: "RS256",
			Use:       "sig",
		}}}
		writeJSON(w, set)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if id, secret, ok := r.BasicAuth(); ok && id == testClientID && secret == testClientSecret {
			m.tokenAuth = "basic"
		} else if r.PostFormValue("client_id") == testClientID && r.PostFormValue("client_secret") == testClientSecret {
			m.tokenAuth = "post"
		} else {
			http.Error(w, "invalid client", http.StatusUnauthorized)
			return
		}
		idToken := m.mintIDToken(t, m.signKey, "RS256", m.idTokClaim)
		writeJSON(w, map[string]any{
			"access_token": "mock-access-token",
			"id_token":     idToken,
			"token_type":   "Bearer",
		})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer mock-access-token" {
			http.Error(w, "missing bearer", http.StatusUnauthorized)
			return
		}
		writeJSON(w, m.userinfo)
	})

	m.ts = httptest.NewServer(mux)
	m.baseURL = m.ts.URL
	t.Cleanup(m.ts.Close)
	return m
}

// mintIDToken signs an id_token with the given key/alg. A separate key lets a
// test forge a token the JWKS will not validate; alg="none" produces an
// unsigned token.
func (m *mockIdP) mintIDToken(t *testing.T, key *rsa.PrivateKey, alg string, claims jwt.MapClaims) string {
	t.Helper()
	full := jwt.MapClaims{
		"iss": m.issuerValue(),
		"aud": testClientID,
		"sub": "default-sub",
		"iat": time.Now().Unix(),
		"exp": time.Now().Add(10 * time.Minute).Unix(),
	}
	for k, v := range claims {
		full[k] = v
	}
	if alg == "none" {
		tok := jwt.NewWithClaims(jwt.SigningMethodNone, full)
		tok.Header["kid"] = testKID
		s, err := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
		if err != nil {
			t.Fatalf("sign none: %v", err)
		}
		return s
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, full)
	if !m.omitKID {
		tok.Header["kid"] = testKID
	}
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatalf("sign RS256: %v", err)
	}
	return s
}

// resolved builds the resolvedProvider the service would assemble from discovery
// — without touching the global server config.
func (m *mockIdP) resolved(t *testing.T) *resolvedProvider {
	t.Helper()
	meta, err := fetchOIDCMetadata(context.Background(), m.baseURL)
	if err != nil {
		t.Fatalf("fetchOIDCMetadata: %v", err)
	}
	return &resolvedProvider{
		provider: &config.OAuthProvider{
			Channel:      "oidc",
			Type:         "oidc",
			ClientID:     testClientID,
			ClientSecret: testClientSecret,
			Issuer:       m.baseURL,
			RedirectURI:  "https://ragflow.example.com/api/v1/auth/oauth/oidc/callback",
		},
		issuer:         meta.Issuer,
		authURL:        meta.AuthorizationEndpoint,
		tokenURL:       meta.TokenEndpoint,
		userinfoURL:    meta.UserinfoEndpoint,
		jwksURI:        meta.JWKSURI,
		signingAlgs:    resolveSigningAlgs(meta.SigningAlgsSupported),
		tokenAuthBasic: useClientSecretBasic(meta.TokenAuthMethods),
		oidc:           true,
	}
}

func newTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return key
}

func newResolvedMockIdP(t *testing.T) (*mockIdP, *resolvedProvider) {
	t.Helper()
	resetOIDCCaches(t)
	m := newMockIdP(t)
	return m, m.resolved(t)
}

// newWarmMockIdP returns a mock IdP whose signing key is already in the JWKS
// cache.
func newWarmMockIdP(t *testing.T, omitKID bool) (*mockIdP, *resolvedProvider) {
	t.Helper()
	m, r := newResolvedMockIdP(t)
	m.omitKID = omitKID
	if _, err := verifyIDToken(context.Background(), r, m.mintIDToken(t, m.signKey, "RS256", nil)); err != nil {
		t.Fatalf("warm-up verify: %v", err)
	}
	return m, r
}

func exchangeAndFetchUserInfo(t *testing.T, r *resolvedProvider) *normalizedUser {
	t.Helper()
	tok, err := exchangeCode(context.Background(), r, "code")
	if err != nil {
		t.Fatalf("exchangeCode: %v", err)
	}
	user, err := fetchUserInfo(context.Background(), r, tok)
	if err != nil {
		t.Fatalf("fetchUserInfo: %v", err)
	}
	return user
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// --- discovery -------------------------------------------------------------

func TestOIDCDiscoveryAndSigningAlgs(t *testing.T) {
	resetOIDCCaches(t)
	m := newMockIdP(t)

	meta, err := fetchOIDCMetadata(context.Background(), m.baseURL)
	if err != nil {
		t.Fatalf("fetchOIDCMetadata: %v", err)
	}
	if meta.Issuer != m.baseURL || meta.TokenEndpoint != m.baseURL+"/token" || meta.JWKSURI != m.baseURL+"/jwks" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	// The HS256/"none" algorithms the IdP advertises must be filtered out of the
	// accepted set, leaving only the asymmetric RS256 (RSA/HMAC confusion guard).
	algs := resolveSigningAlgs(meta.SigningAlgsSupported)
	if len(algs) != 1 || algs[0] != "RS256" {
		t.Fatalf("expected [RS256], got %v", algs)
	}
}

// --- full happy-path callback pipeline -------------------------------------

func TestOIDCCallbackPipeline(t *testing.T) {
	resetOIDCCaches(t)
	m := newMockIdP(t)
	// Example SSO shape: no "username" claim, so preferred_username wins; the
	// avatar arrives only via userinfo's "picture", which must override.
	m.idTokClaim = jwt.MapClaims{
		"sub":                "user-0001",
		"preferred_username": "jd456",
		"name":               "Jane Doe",
		"email":              "jd456@example.com",
	}
	m.userinfo = map[string]any{
		"sub":            "user-0001",
		"email":          "jd456@example.com",
		"email_verified": true,
		"picture":        "https://idp.example.com/avatars/jd456.png",
	}

	ctx := context.Background()
	r := m.resolved(t)

	tok, err := exchangeCode(ctx, r, "auth-code-xyz")
	if err != nil {
		t.Fatalf("exchangeCode: %v", err)
	}
	if tok.AccessToken != "mock-access-token" || tok.IDToken == "" {
		t.Fatalf("unexpected token response: %+v", tok)
	}

	info, err := fetchUserInfo(ctx, r, tok)
	if err != nil {
		t.Fatalf("fetchUserInfo: %v", err)
	}
	if info.Email != "jd456@example.com" {
		t.Errorf("email = %q", info.Email)
	}
	if info.Username != "jd456" {
		t.Errorf("username = %q, want jd456 (preferred_username)", info.Username)
	}
	if info.Nickname != "Jane Doe" {
		t.Errorf("nickname = %q, want Jane Doe", info.Nickname)
	}
	if info.Avatar != "https://idp.example.com/avatars/jd456.png" {
		t.Errorf("avatar = %q, want userinfo picture", info.Avatar)
	}
	if !info.EmailVerified {
		t.Error("expected EmailVerified=true from userinfo email_verified")
	}
	if info.Subject != "user-0001" {
		t.Errorf("subject = %q, want user-0001", info.Subject)
	}
}

// --- adversarial ID-token verification -------------------------------------

func TestVerifyIDTokenRejections(t *testing.T) {
	resetOIDCCaches(t)

	t.Run("valid token passes", func(t *testing.T) {
		m := newMockIdP(t)
		r := m.resolved(t)
		idt := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{"email": "ok@example.com"})
		claims, err := verifyIDToken(context.Background(), r, idt)
		if err != nil {
			t.Fatalf("expected valid token, got error: %v", err)
		}
		if claims["email"] != "ok@example.com" {
			t.Fatalf("claims not returned: %v", claims)
		}
	})

	t.Run("wrong audience rejected", func(t *testing.T) {
		m := newMockIdP(t)
		r := m.resolved(t)
		idt := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{"aud": "some-other-client"})
		if _, err := verifyIDToken(context.Background(), r, idt); err == nil {
			t.Fatal("expected audience mismatch to be rejected")
		}
	})

	t.Run("wrong issuer rejected", func(t *testing.T) {
		m := newMockIdP(t)
		r := m.resolved(t)
		idt := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{"iss": "https://evil.example.com"})
		if _, err := verifyIDToken(context.Background(), r, idt); err == nil {
			t.Fatal("expected issuer mismatch to be rejected")
		}
	})

	t.Run("alg none rejected", func(t *testing.T) {
		m := newMockIdP(t)
		r := m.resolved(t)
		idt := m.mintIDToken(t, m.signKey, "none", jwt.MapClaims{})
		if _, err := verifyIDToken(context.Background(), r, idt); err == nil {
			t.Fatal("expected alg=none to be rejected")
		}
	})

	t.Run("signature by unknown key rejected", func(t *testing.T) {
		m := newMockIdP(t)
		r := m.resolved(t)
		// Same kid, different key: JWKS lookup finds the published key, signature
		// check fails.
		idt := m.mintIDToken(t, newTestKey(t), "RS256", jwt.MapClaims{})
		if _, err := verifyIDToken(context.Background(), r, idt); err == nil {
			t.Fatal("expected forged-signature token to be rejected")
		}
	})

	t.Run("expired token rejected", func(t *testing.T) {
		m := newMockIdP(t)
		r := m.resolved(t)
		idt := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{
			"iat": time.Now().Add(-2 * time.Hour).Unix(),
			"exp": time.Now().Add(-1 * time.Hour).Unix(),
		})
		if _, err := verifyIDToken(context.Background(), r, idt); err == nil {
			t.Fatal("expected expired token to be rejected")
		}
	})
}

// TestVerifyIDTokenDiscoveredIssuerTrailingSlash reproduces a common real-world case: the
// provider advertises an issuer WITH a trailing slash ("…/oidc/") while the
// configured discovery URL has none ("…/oidc"), and the ID token's `iss` carries
// the slash. Verification must use the DISCOVERED issuer, not the config string,
// or real logins fail with "token has invalid issuer".
func TestVerifyIDTokenDiscoveredIssuerTrailingSlash(t *testing.T) {
	resetOIDCCaches(t)
	m := newMockIdP(t)
	m.issuer = m.baseURL + "/" // discovery + id_token iss carry the trailing slash

	r := m.resolved(t)
	if r.issuer == r.provider.Issuer {
		t.Fatalf("precondition: discovered issuer %q should differ from config %q", r.issuer, r.provider.Issuer)
	}
	if r.issuer != m.baseURL+"/" {
		t.Fatalf("resolved issuer = %q, want %q", r.issuer, m.baseURL+"/")
	}
	idt := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{"email": "slash@example.com"})
	if _, err := verifyIDToken(context.Background(), r, idt); err != nil {
		t.Fatalf("expected trailing-slash discovered issuer to verify, got: %v", err)
	}
}

// --- claim normalization precedence ----------------------------------------
func TestNormalizeUserClaims(t *testing.T) {
	cases := []struct {
		name                                      string
		claims                                    map[string]any
		provider                                  *config.OAuthProvider
		wantUser, wantNick, wantEmail, wantAvatar string
	}{
		{
			name:     "username claim wins over all (default mapping)",
			claims:   map[string]any{"username": "u1", "preferred_username": "p1", "sub": "s1"},
			wantUser: "u1",
			wantNick: "u1",
		},
		{
			name:     "preferred_username over sub (default mapping)",
			claims:   map[string]any{"preferred_username": "p1", "sub": "s1"},
			wantUser: "p1",
			wantNick: "p1",
		},
		{
			name:     "sub as last id fallback (default mapping)",
			claims:   map[string]any{"sub": "s1"},
			wantUser: "s1",
			wantNick: "s1",
		},
		{
			name:      "email prefix when no id claim",
			claims:    map[string]any{"email": "alice@example.com"},
			wantUser:  "alice",
			wantNick:  "alice",
			wantEmail: "alice@example.com",
		},
		{
			name:     "nickname prefers nickname then name",
			claims:   map[string]any{"sub": "s1", "name": "Full Name", "nickname": "Nick"},
			wantUser: "s1",
			wantNick: "Nick",
		},
		{
			name:       "avatar_url over picture",
			claims:     map[string]any{"sub": "s1", "avatar_url": "A", "picture": "P"},
			wantUser:   "s1",
			wantNick:   "s1",
			wantAvatar: "A",
		},
		{
			// Configurable mapping: a deployment can point username at a
			// provider-specific id claim, taking precedence over the defaults.
			name:     "configured username_claims uses a provider-specific claim",
			claims:   map[string]any{"org_uid": "x500", "preferred_username": "p1", "sub": "s1"},
			provider: &config.OAuthProvider{UsernameClaims: []string{"org_uid", "preferred_username", "sub"}},
			wantUser: "x500",
			wantNick: "x500",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeUser(tc.claims, tc.provider)
			if got.Username != tc.wantUser {
				t.Errorf("username = %q, want %q", got.Username, tc.wantUser)
			}
			if got.Nickname != tc.wantNick {
				t.Errorf("nickname = %q, want %q", got.Nickname, tc.wantNick)
			}
			if tc.wantEmail != "" && got.Email != tc.wantEmail {
				t.Errorf("email = %q, want %q", got.Email, tc.wantEmail)
			}
			if tc.wantAvatar != "" && got.Avatar != tc.wantAvatar {
				t.Errorf("avatar = %q, want %q", got.Avatar, tc.wantAvatar)
			}
		})
	}
}

// TestExchangeCodeTokenAuthMethod checks that the token request uses
// client_secret_basic unless the provider supports only client_secret_post.
func TestExchangeCodeTokenAuthMethod(t *testing.T) {
	for _, tc := range []struct {
		name    string
		methods []string
		want    string
	}{
		{"absent defaults to basic", nil, "basic"},
		{"basic advertised", []string{"client_secret_post", "client_secret_basic"}, "basic"},
		{"post only", []string{"client_secret_post"}, "post"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetOIDCCaches(t)
			m := newMockIdP(t)
			m.authMethods = tc.methods
			if _, err := exchangeCode(context.Background(), m.resolved(t), "code"); err != nil {
				t.Fatalf("exchangeCode: %v", err)
			}
			if m.tokenAuth != tc.want {
				t.Errorf("token auth = %q, want %q", m.tokenAuth, tc.want)
			}
		})
	}
}

// TestUserinfoEmailNeedsOwnVerification checks that email_verified from the ID
// token does not carry over to a different email returned by userinfo.
func TestUserinfoEmailNeedsOwnVerification(t *testing.T) {
	m, r := newResolvedMockIdP(t)
	m.idTokClaim = jwt.MapClaims{"sub": "u1", "email": "owned@example.com", "email_verified": true}

	for _, tc := range []struct {
		name     string
		userinfo map[string]any
		want     bool
	}{
		{"different email without claim", map[string]any{"sub": "u1", "email": "victim@example.com"}, false},
		{"same email without claim", map[string]any{"sub": "u1", "email": "owned@example.com"}, true},
		{"different email verified by userinfo", map[string]any{"sub": "u1", "email": "new@example.com", "email_verified": true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.userinfo = tc.userinfo
			user := exchangeAndFetchUserInfo(t, r)
			if user.EmailVerified != tc.want {
				t.Errorf("email %q verified = %v, want %v", user.Email, user.EmailVerified, tc.want)
			}
		})
	}
}

// TestEmailVerifiedCoversOnlyEmailClaim checks that email_verified does not
// verify a different address taken from a configured custom claim.
func TestEmailVerifiedCoversOnlyEmailClaim(t *testing.T) {
	m, r := newResolvedMockIdP(t)
	r.provider.EmailClaims = []string{"mail", "email"}
	own := map[string]any{"sub": "u1", "email": "own@example.com", "email_verified": true}
	custom := map[string]any{"sub": "u1", "email": "own@example.com", "email_verified": true, "mail": "victim@example.com"}

	for _, tc := range []struct {
		name              string
		idToken, userinfo map[string]any
		wantEmail         string
		want              bool
	}{
		{"custom claim in id token", custom, map[string]any{"sub": "u1"}, "victim@example.com", false},
		{"custom claim in userinfo", own, custom, "victim@example.com", false},
		{"custom claim equals email", own, map[string]any{"sub": "u1", "mail": "own@example.com"}, "own@example.com", true},
		{"email claim as fallback", own, own, "own@example.com", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.idTokClaim, m.userinfo = tc.idToken, tc.userinfo
			user := exchangeAndFetchUserInfo(t, r)
			if user.Email != tc.wantEmail || user.EmailVerified != tc.want {
				t.Errorf("email %q verified = %v, want %q %v", user.Email, user.EmailVerified, tc.wantEmail, tc.want)
			}
		})
	}
}

// TestVerifyIDTokenWithoutKIDUsesSoleSigningKey checks that a token without kid
// verifies against a JWKS that holds exactly one signing key.
func TestVerifyIDTokenWithoutKIDUsesSoleSigningKey(t *testing.T) {
	resetOIDCCaches(t)
	m := newMockIdP(t)
	m.omitKID = true
	token := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{"sub": "no-kid"})
	if _, err := verifyIDToken(context.Background(), m.resolved(t), token); err != nil {
		t.Fatalf("verifyIDToken without kid: %v", err)
	}
}

// TestVerifyIDTokenKeyRotationWithWarmCache checks that a token signed by a
// rotated key that reuses the kid, or carries none, verifies after one JWKS
// refresh, and that the refresh stays rate-limited.
func TestVerifyIDTokenKeyRotationWithWarmCache(t *testing.T) {
	for _, tc := range []struct {
		name    string
		omitKID bool
	}{
		{"reused kid", false},
		{"absent kid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, r := newWarmMockIdP(t, tc.omitKID)
			m.signKey = newTestKey(t)
			token := m.mintIDToken(t, m.signKey, "RS256", jwt.MapClaims{"sub": "rotated"})

			if _, err := verifyIDToken(context.Background(), r, token); err == nil {
				t.Fatal("expected rejection while the JWKS refresh is rate-limited")
			}

			ageJWKSRefreshAttempt(r.jwksURI)

			claims, err := verifyIDToken(context.Background(), r, token)
			if err != nil {
				t.Fatalf("verify after rotation: %v", err)
			}
			if claims["sub"] != "rotated" {
				t.Errorf("sub = %v, want rotated", claims["sub"])
			}
		})
	}
}

// TestVerifyIDTokenFailedJWKSRefreshIsRateLimited checks that a failed forced
// JWKS refresh keeps the cached keys and blocks further refresh attempts until
// the cooldown has passed.
func TestVerifyIDTokenFailedJWKSRefreshIsRateLimited(t *testing.T) {
	m, r := newWarmMockIdP(t, false)
	forged := m.mintIDToken(t, newTestKey(t), "RS256", nil)

	m.jwksFail = true
	ageJWKSRefreshAttempt(r.jwksURI)
	hits := m.jwksHits.Load()
	for range 3 {
		if _, err := verifyIDToken(context.Background(), r, forged); err == nil {
			t.Fatal("expected forged token to be rejected")
		}
	}
	if got := m.jwksHits.Load() - hits; got != 1 {
		t.Fatalf("JWKS requests after failed refresh = %d, want 1", got)
	}

	if _, err := verifyIDToken(context.Background(), r, m.mintIDToken(t, m.signKey, "RS256", nil)); err != nil {
		t.Fatalf("cached key must still verify after a failed refresh: %v", err)
	}
}

// ageJWKSRefreshAttempt moves the last JWKS fetch attempt for uri past the
// refresh cooldown.
func ageJWKSRefreshAttempt(uri string) {
	jwksMu.Lock()
	jwksCache[uri].attemptedAt = time.Now().Add(-2 * jwksRefreshCooldown)
	jwksMu.Unlock()
}

// TestFetchOIDCMetadataRejectsInvalidDiscovery checks that discovery fails for
// an issuer other than the configured one and for a missing jwks_uri.
func TestFetchOIDCMetadataRejectsInvalidDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(m *mockIdP)
	}{
		{"issuer mismatch", func(m *mockIdP) { m.issuer = "https://evil.example.com" }},
		{"missing jwks_uri", func(m *mockIdP) { m.omitJWKSURI = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetOIDCCaches(t)
			m := newMockIdP(t)
			tc.setup(m)
			if _, err := fetchOIDCMetadata(context.Background(), m.baseURL); err == nil {
				t.Fatal("expected discovery to be rejected")
			}
		})
	}
}

// TestFetchUserInfoOIDCRequiresIDTokenAndSub checks that an OIDC callback fails
// without an ID token or when userinfo omits the subject.
func TestFetchUserInfoOIDCRequiresIDTokenAndSub(t *testing.T) {
	m, r := newResolvedMockIdP(t)
	ctx := context.Background()
	m.idTokClaim = jwt.MapClaims{"sub": "u1", "email": "u1@example.com", "email_verified": true}
	m.userinfo = map[string]any{"email": "u1@example.com", "email_verified": true}

	if _, err := fetchUserInfo(ctx, r, &tokenResponse{AccessToken: "mock-access-token"}); err == nil {
		t.Error("expected a token response without id_token to be rejected")
	}
	tok, err := exchangeCode(ctx, r, "code")
	if err != nil {
		t.Fatalf("exchangeCode: %v", err)
	}
	if _, err := fetchUserInfo(ctx, r, tok); err == nil {
		t.Error("expected userinfo without sub to be rejected")
	}
}

// TestUserinfoCannotVerifyIDTokenEmail checks that a userinfo email_verified
// flag does not verify an email that only the ID token supplies.
func TestUserinfoCannotVerifyIDTokenEmail(t *testing.T) {
	m, r := newResolvedMockIdP(t)
	m.idTokClaim = jwt.MapClaims{"sub": "u1", "email": "id@example.com", "email_verified": false}
	m.userinfo = map[string]any{"sub": "u1", "email_verified": true}
	user := exchangeAndFetchUserInfo(t, r)
	if user.Email != "id@example.com" || user.EmailVerified {
		t.Errorf("email %q verified = %v, want id@example.com unverified", user.Email, user.EmailVerified)
	}
}

// TestVerifyIDTokenConcurrentRotationSharesRefresh checks that concurrent
// callbacks after a key rotation wait for the same JWKS refresh.
func TestVerifyIDTokenConcurrentRotationSharesRefresh(t *testing.T) {
	const callers = 5
	m, r := newWarmMockIdP(t, false)
	m.signKey = newTestKey(t)
	m.jwksDelay = 200 * time.Millisecond
	token := m.mintIDToken(t, m.signKey, "RS256", nil)
	ageJWKSRefreshAttempt(r.jwksURI)
	hits := m.jwksHits.Load()

	errs := make(chan error, callers)
	for range callers {
		go func() {
			_, err := verifyIDToken(context.Background(), r, token)
			errs <- err
		}()
	}
	for range callers {
		if err := <-errs; err != nil {
			t.Errorf("verify after rotation: %v", err)
		}
	}
	if got := m.jwksHits.Load() - hits; got != 1 {
		t.Errorf("JWKS requests = %d, want 1", got)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read timeout") }

// TestReadProviderBodyRejectsIncompleteBodies checks that a body read error or
// an oversized body fails instead of returning a usable prefix.
func TestReadProviderBodyRejectsIncompleteBodies(t *testing.T) {
	for _, tc := range []struct {
		name string
		body io.Reader
	}{
		{"read error", io.MultiReader(strings.NewReader(`{"access_token":"x"}`), failingReader{})},
		{"oversized", strings.NewReader(`{"access_token":"x"}` + strings.Repeat(" ", oauthMaxBodyBytes))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readProviderBody(&http.Response{Body: io.NopCloser(tc.body)}); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestOAuthClientRejectsHTTPSDowngrade(t *testing.T) {
	var plainHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { plainHits.Add(1) }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusTemporaryRedirect))
	defer secure.Close()

	client := *oauthHTTPClient
	client.Transport = secure.Client().Transport
	if resp, err := client.Get(secure.URL); err == nil {
		resp.Body.Close()
		t.Error("redirect from https to http was followed")
	}
	if plainHits.Load() != 0 {
		t.Error("request reached the http endpoint")
	}
}

func TestFetchOIDCMetadataRejectsHTTPSDowngrade(t *testing.T) {
	resetOIDCCaches(t)
	var base string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                 base,
			"authorization_endpoint": base + "/authorize",
			"token_endpoint":         "http://idp.example.com/token",
			"jwks_uri":               base + "/jwks",
		})
	}))
	defer ts.Close()
	base = ts.URL

	orig := oauthHTTPClient.Transport
	oauthHTTPClient.Transport = ts.Client().Transport
	defer func() { oauthHTTPClient.Transport = orig }()

	if _, err := fetchOIDCMetadata(context.Background(), base); err == nil || !strings.Contains(err.Error(), "non-HTTPS endpoint") {
		t.Fatalf("err = %v, want non-HTTPS endpoint rejection", err)
	}
}
