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
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/server"
	"ragflow/internal/server/config"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

// LoginChannel is one SSO channel offered on the login page.
type LoginChannel struct {
	Channel     string `json:"channel"`
	DisplayName string `json:"display_name"`
	Icon        string `json:"icon"`
}

// GetLoginChannels lists the channels configured under the top-level `oauth:`
// block, sorted by channel name so the login page renders a stable order.
func (s *UserService) GetLoginChannels() ([]*LoginChannel, common.ErrorCode, error) {
	providers := server.GetConfig().GetOAuthConfig().Providers
	channels := make([]*LoginChannel, 0, len(providers))
	for _, p := range providers {
		channels = append(channels, &LoginChannel{
			Channel:     p.Channel,
			DisplayName: p.DisplayName,
			Icon:        p.Icon,
		})
	}
	sort.Slice(channels, func(i, j int) bool {
		return channels[i].Channel < channels[j].Channel
	})
	return channels, common.CodeSuccess, nil
}

// OAuthLoginInit prepares a redirect to the channel's authorization URL.
// The returned state must also be set as a short-lived cookie on the caller
// so the callback can perform a CSRF check that ties the state token to the
// browser that initiated the flow.
type OAuthLoginInit struct {
	State        string
	AuthURL      string
	Channel      string
	CookieMaxAge time.Duration
}

// OAuthCallbackResult is returned to the handler after a successful callback
// so it can mint the user-facing auth response (cookie + redirect).
type OAuthCallbackResult struct {
	User      *entity.User
	IsNewUser bool
}

// oauthStateTTL bounds how long an in-flight login may take between the
// redirect to the IdP and the callback.
const oauthStateTTL = 10 * time.Minute

// oauthHTTPTimeout bounds one identity-provider request, response body included.
const oauthHTTPTimeout = 30 * time.Second

// oauthMaxBodyBytes caps every provider response body.
const oauthMaxBodyBytes = 1 << 20

// oauthHTTPClient talks to the configured identity provider. The provider may
// sit on a private network, and the payloads carry client secrets and tokens,
// so the client applies no private-host block and logs no payloads.
var oauthHTTPClient = &http.Client{Timeout: oauthHTTPTimeout, CheckRedirect: rejectInsecureRedirect}

// oauthMaxRedirects matches the net/http default limit.
const oauthMaxRedirects = 10

// rejectInsecureRedirect stops a redirect from HTTPS to another scheme, which
// would send client secrets and tokens in cleartext.
func rejectInsecureRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= oauthMaxRedirects {
		return fmt.Errorf("stopped after %d redirects", oauthMaxRedirects)
	}
	if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return fmt.Errorf("refusing redirect from https to %s", req.URL.Scheme)
	}
	return nil
}

// isHTTPS reports whether rawURL uses the https scheme.
func isHTTPS(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.Scheme == "https"
}

// ---------------------------------------------------------------------------
// OIDC discovery + JWKS caches
// ---------------------------------------------------------------------------

// oidcMetadata is the subset of the OIDC discovery document we consume.
type oidcMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	UserinfoEndpoint      string   `json:"userinfo_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	SigningAlgsSupported  []string `json:"id_token_signing_alg_values_supported"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
}

type cachedMetadata struct {
	meta      *oidcMetadata
	fetchedAt time.Time
}

type cachedJWKS struct {
	set       *jose.JSONWebKeySet
	fetchedAt time.Time
	// attemptedAt is the start of the last fetch attempt, successful or not.
	attemptedAt time.Time
}

var (
	oidcMetaCache = map[string]*cachedMetadata{}
	oidcMetaMu    sync.Mutex

	jwksCache = map[string]*cachedJWKS{}
	jwksMu    sync.Mutex
	// jwksFetches lets concurrent callers share one in-flight JWKS fetch per URI.
	jwksFetches singleflight.Group

	// discoveryTTL keeps discovery/JWKS lookups cheap; a login burst for 100+
	// users should not re-fetch the discovery document every time.
	discoveryTTL = time.Hour

	// jwksRefreshCooldown is the minimum interval between forced JWKS refresh
	// attempts for one URI.
	jwksRefreshCooldown = time.Minute
)

// Asymmetric signing algorithms safe to accept for OIDC ID tokens. Symmetric
// HMAC (HS*) and "none" are intentionally excluded: when the verification key
// is the asymmetric public key from the provider's JWKS, accepting HS256 lets
// an attacker forge tokens by HMAC-signing with the public key bytes
// (RSA/HMAC algorithm-confusion, CWE-347); "none" disables verification
// entirely.
var allowedOIDCSigningAlgs = map[string]struct{}{
	"RS256": {}, "RS384": {}, "RS512": {},
	"ES256": {}, "ES384": {}, "ES512": {},
	"PS256": {}, "PS384": {}, "PS512": {},
	"EdDSA": {},
}

// resolveSigningAlgs intersects the provider-advertised algorithms with the
// safe allowlist, falling back to RS256 (the OIDC Core spec default) — never
// to whatever a JWT header claims at verification time.
func resolveSigningAlgs(advertised []string) []string {
	safe := make([]string, 0, len(advertised))
	for _, a := range advertised {
		if _, ok := allowedOIDCSigningAlgs[a]; ok {
			safe = append(safe, a)
		}
	}
	if len(safe) == 0 {
		return []string{"RS256"}
	}
	return safe
}

func fetchOIDCMetadata(ctx context.Context, issuer string) (*oidcMetadata, error) {
	oidcMetaMu.Lock()
	if c, ok := oidcMetaCache[issuer]; ok && time.Since(c.fetchedAt) < discoveryTTL {
		m := c.meta
		oidcMetaMu.Unlock()
		return m, nil
	}
	oidcMetaMu.Unlock()

	metaURL := strings.TrimRight(issuer, "/") + "/.well-known/openid-configuration"
	body, err := httpGet(ctx, metaURL, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch OIDC metadata: %w", err)
	}
	var m oidcMetadata
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("decode OIDC metadata: %w", err)
	}
	if m.Issuer == "" || m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" || m.JWKSURI == "" {
		return nil, fmt.Errorf("incomplete OIDC metadata from %s", metaURL)
	}
	// OIDC Discovery 1.0 §4.3; a trailing slash difference is tolerated.
	if strings.TrimRight(m.Issuer, "/") != strings.TrimRight(issuer, "/") {
		return nil, fmt.Errorf("OIDC metadata issuer %q does not match configured issuer %q", m.Issuer, issuer)
	}
	// An issuer configured with HTTPS must not downgrade its endpoints.
	if isHTTPS(issuer) {
		for _, endpoint := range []string{m.AuthorizationEndpoint, m.TokenEndpoint, m.UserinfoEndpoint, m.JWKSURI} {
			if endpoint != "" && !isHTTPS(endpoint) {
				return nil, fmt.Errorf("OIDC metadata of HTTPS issuer %q lists non-HTTPS endpoint %q", issuer, endpoint)
			}
		}
	}

	oidcMetaMu.Lock()
	oidcMetaCache[issuer] = &cachedMetadata{meta: &m, fetchedAt: time.Now()}
	oidcMetaMu.Unlock()
	return &m, nil
}

// fetchJWKS returns the provider's JWKS, cached for discoveryTTL. When force is
// true the cache is bypassed unless a fetch was attempted within
// jwksRefreshCooldown, so tokens carrying unknown kids or bad signatures cannot
// trigger a fetch on every request. Concurrent callers share one in-flight
// fetch, and a failed forced refresh keeps the cached set.
func fetchJWKS(ctx context.Context, uri string, force bool) (*jose.JSONWebKeySet, error) {
	jwksMu.Lock()
	e, ok := jwksCache[uri]
	jwksMu.Unlock()
	if ok && !force && time.Since(e.fetchedAt) < discoveryTTL {
		return e.set, nil
	}

	ch := jwksFetches.DoChan(uri, func() (interface{}, error) {
		return refreshJWKS(context.WithoutCancel(ctx), uri)
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*jose.JSONWebKeySet), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// refreshJWKS fetches the JWKS unless a fresh cached set was fetched or
// attempted within jwksRefreshCooldown.
func refreshJWKS(ctx context.Context, uri string) (*jose.JSONWebKeySet, error) {
	jwksMu.Lock()
	if e, ok := jwksCache[uri]; ok && time.Since(e.fetchedAt) < discoveryTTL {
		if time.Since(e.attemptedAt) < jwksRefreshCooldown {
			s := e.set
			jwksMu.Unlock()
			return s, nil
		}
		e.attemptedAt = time.Now()
	}
	jwksMu.Unlock()

	body, err := httpGet(ctx, uri, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch JWKS: %w", err)
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("decode JWKS: %w", err)
	}

	jwksMu.Lock()
	now := time.Now()
	jwksCache[uri] = &cachedJWKS{set: &set, fetchedAt: now, attemptedAt: now}
	jwksMu.Unlock()
	return &set, nil
}

// ---------------------------------------------------------------------------
// provider resolution
// ---------------------------------------------------------------------------

// resolvedProvider merges static config with OIDC-discovered endpoints.
type resolvedProvider struct {
	provider    *config.OAuthProvider
	issuer      string
	authURL     string
	tokenURL    string
	userinfoURL string
	jwksURI     string
	signingAlgs []string
	// tokenAuthBasic sends the client credentials as HTTP Basic auth
	// (client_secret_basic) instead of in the form body (client_secret_post).
	tokenAuthBasic bool
	// oidc requires a verified ID token whose sub the userinfo response matches.
	oidc bool
}

func (s *UserService) resolveProvider(ctx context.Context, channel string) (*resolvedProvider, common.ErrorCode, error) {
	p, ok := server.GetConfig().GetOAuthConfig().Providers[channel]
	if !ok {
		return nil, common.CodeNotFound, fmt.Errorf("unknown login channel: %s", channel)
	}
	r := &resolvedProvider{
		provider:    p,
		issuer:      p.Issuer,
		authURL:     p.AuthorizationURL,
		tokenURL:    p.TokenURL,
		userinfoURL: p.UserinfoURL,
	}
	if strings.EqualFold(p.Type, "oidc") || p.Issuer != "" {
		if p.Issuer == "" {
			return nil, common.CodeExceptionError, fmt.Errorf("oidc channel %q missing issuer", channel)
		}
		m, err := fetchOIDCMetadata(ctx, p.Issuer)
		if err != nil {
			return nil, common.CodeServerError, err
		}
		// The ID token's `iss` must equal the issuer the provider DECLARES in its
		// discovery document, not the configured discovery base — they differ
		// routinely by a trailing slash (e.g. a provider advertises
		// "https://idp.example.com/oidc/" while the config carries it without
		// the slash). Verify against the discovered value (OIDC Core §3.1.3.7).
		if m.Issuer != "" {
			r.issuer = m.Issuer
		}
		r.authURL = m.AuthorizationEndpoint
		r.tokenURL = m.TokenEndpoint
		r.userinfoURL = m.UserinfoEndpoint
		r.jwksURI = m.JWKSURI
		r.signingAlgs = resolveSigningAlgs(m.SigningAlgsSupported)
		r.tokenAuthBasic = useClientSecretBasic(m.TokenAuthMethods)
		r.oidc = true
	}
	if r.authURL == "" || r.tokenURL == "" {
		return nil, common.CodeExceptionError, fmt.Errorf("channel %q has no usable endpoints", channel)
	}
	return r, common.CodeSuccess, nil
}

// ---------------------------------------------------------------------------
// login initiate
// ---------------------------------------------------------------------------

func (s *UserService) OAuthLoginInitiate(ctx context.Context, channel string, redis *kvrocks.Client) (*OAuthLoginInit, common.ErrorCode, error) {
	r, code, err := s.resolveProvider(ctx, channel)
	if err != nil {
		return nil, code, err
	}

	state := common.GenerateUUID()
	if redis != nil {
		// consume-once CSRF/replay guard, complementary to the state cookie.
		if !redis.Set(ctx, oauthStateKey(channel, state), channel, oauthStateTTL) {
			return nil, common.CodeServerError, fmt.Errorf("persist oauth state")
		}
	}

	params := url.Values{}
	params.Set("client_id", r.provider.ClientID)
	params.Set("redirect_uri", r.provider.RedirectURI)
	params.Set("response_type", "code")
	if r.provider.Scope != "" {
		params.Set("scope", r.provider.Scope)
	}
	params.Set("state", state)

	sep := "?"
	if strings.Contains(r.authURL, "?") {
		sep = "&"
	}
	return &OAuthLoginInit{
		State:        state,
		AuthURL:      r.authURL + sep + params.Encode(),
		Channel:      channel,
		CookieMaxAge: oauthStateTTL,
	}, common.CodeSuccess, nil
}

// ---------------------------------------------------------------------------
// callback
// ---------------------------------------------------------------------------

func (s *UserService) OAuthCallback(ctx context.Context, channel, code, callbackState, expectedState string, redis *kvrocks.Client) (*OAuthCallbackResult, common.ErrorCode, error) {
	if code == "" {
		return nil, common.CodeArgumentError, fmt.Errorf("missing authorization code")
	}

	// CSRF: double-submit cookie. The state echoed by the IdP must match the
	// state we set as an HttpOnly cookie on this browser at initiate time.
	if callbackState == "" || expectedState == "" ||
		subtle.ConstantTimeCompare([]byte(callbackState), []byte(expectedState)) != 1 {
		return nil, common.CodeAuthenticationError, fmt.Errorf("invalid oauth state")
	}
	// Consume-once in redis defends against replay even if the cookie leaks.
	// The compare-and-delete is atomic, so exactly one callback consumes a state.
	if redis != nil {
		consumed, err := redis.DeleteIfEqual(ctx, oauthStateKey(channel, callbackState), channel)
		if err != nil {
			return nil, common.CodeServerError, fmt.Errorf("consume oauth state: %w", err)
		}
		if !consumed {
			return nil, common.CodeAuthenticationError, fmt.Errorf("oauth state expired or already used")
		}
	}

	r, rcode, err := s.resolveProvider(ctx, channel)
	if err != nil {
		return nil, rcode, err
	}

	tok, err := exchangeCode(ctx, r, code)
	if err != nil {
		return nil, common.CodeServerError, err
	}

	info, err := fetchUserInfo(ctx, r, tok)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if info.Email == "" {
		return nil, common.CodeDataError, fmt.Errorf("identity provider did not return an email address")
	}

	user, isNew, ucode, err := s.upsertOAuthUser(ctx, channel, info)
	if err != nil {
		return nil, ucode, err
	}
	return &OAuthCallbackResult{User: user, IsNewUser: isNew}, common.CodeSuccess, nil
}

// ---------------------------------------------------------------------------
// token exchange + userinfo
// ---------------------------------------------------------------------------

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
}

func exchangeCode(ctx context.Context, r *resolvedProvider, code string) (*tokenResponse, error) {
	form := url.Values{}
	if !r.tokenAuthBasic {
		form.Set("client_id", r.provider.ClientID)
		form.Set("client_secret", r.provider.ClientSecret)
	}
	form.Set("code", code)
	form.Set("redirect_uri", r.provider.RedirectURI)
	form.Set("grant_type", "authorization_code")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if r.tokenAuthBasic {
		// RFC 6749 §2.3.1: both values are form-encoded before Basic encoding.
		req.SetBasicAuth(url.QueryEscape(r.provider.ClientID), url.QueryEscape(r.provider.ClientSecret))
	}

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("exchange authorization code: %w", err)
	}
	defer resp.Body.Close()
	body, err := readProviderBody(resp)
	if err != nil {
		return nil, fmt.Errorf("read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, string(body))
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("decode token response: %w", err)
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("token endpoint did not return an access_token")
	}
	return &tr, nil
}

// normalizedUser is the OIDC-normalized identity (see normalizeUser).
type normalizedUser struct {
	Email         string
	EmailVerified bool
	Subject       string
	Username      string
	Nickname      string
	Avatar        string
}

// fetchUserInfo gathers claims from the verified ID token (OIDC) and the
// userinfo endpoint, with userinfo taking precedence, then normalizes them.
func fetchUserInfo(ctx context.Context, r *resolvedProvider, tok *tokenResponse) (*normalizedUser, error) {
	claims := map[string]interface{}{}
	if r.oidc {
		idClaims, err := verifiedIDTokenClaims(ctx, r, tok)
		if err != nil {
			return nil, err
		}
		maps.Copy(claims, idClaims)
	}
	idTokenUser := normalizeUser(claims, r.provider)
	if r.userinfoURL == "" {
		return idTokenUser, nil
	}

	ui, err := fetchUserinfoClaims(ctx, r, tok, idTokenUser.Subject)
	if err != nil {
		return nil, err
	}
	maps.Copy(claims, ui)
	user := normalizeUser(claims, r.provider)
	user.EmailVerified = mergedEmailVerified(user.Email, idTokenUser, ui, r.provider)
	return user, nil
}

// verifiedIDTokenClaims returns the ID token claims, signature-verified against
// the provider's JWKS with a pinned algorithm allowlist. An OIDC channel never
// proceeds without an ID token that carries a sub.
func verifiedIDTokenClaims(ctx context.Context, r *resolvedProvider, tok *tokenResponse) (jwt.MapClaims, error) {
	if tok.IDToken == "" {
		return nil, fmt.Errorf("token response has no id_token")
	}
	claims, err := verifyIDToken(ctx, r, tok.IDToken)
	if err != nil {
		return nil, fmt.Errorf("verify id token: %w", err)
	}
	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, fmt.Errorf("id token has no sub")
	}
	return claims, nil
}

// fetchUserinfoClaims reads the userinfo endpoint (authoritative back-channel
// over TLS).
func fetchUserinfoClaims(ctx context.Context, r *resolvedProvider, tok *tokenResponse, idTokenSub string) (map[string]interface{}, error) {
	body, err := httpGet(ctx, r.userinfoURL, map[string]string{
		"Authorization": "Bearer " + tok.AccessToken,
	})
	if err != nil {
		return nil, fmt.Errorf("fetch userinfo: %w", err)
	}
	var ui map[string]interface{}
	if err := json.Unmarshal(body, &ui); err != nil {
		return nil, fmt.Errorf("decode userinfo: %w", err)
	}
	// OIDC Core §5.3.2: the userinfo `sub` MUST be present and match the ID
	// token `sub`, since userinfo claims overwrite the ID-token claims.
	if uiSub, _ := ui["sub"].(string); r.oidc && uiSub != idTokenSub {
		return nil, fmt.Errorf("userinfo sub does not match id token sub")
	}
	return ui, nil
}

// mergedEmailVerified reports whether email is verified by the claims source
// that supplies it: userinfo verifies only an email it supplies itself.
func mergedEmailVerified(email string, idTokenUser *normalizedUser, ui map[string]interface{}, p *config.OAuthProvider) bool {
	if _, ok := ui["email_verified"]; ok {
		if uiUser := normalizeUser(ui, p); uiUser.Email == email {
			return uiUser.EmailVerified
		}
	}
	return email == idTokenUser.Email && idTokenUser.EmailVerified
}

// verifyIDToken validates idToken against the cached JWKS. A key error (unknown
// kid, or a signature that fails against a reused kid or the sole key of a
// kid-less set) triggers one rate-limited JWKS refresh and a full re-validation,
// so logins keep working after the IdP rotates its signing key.
func verifyIDToken(ctx context.Context, r *resolvedProvider, idToken string) (jwt.MapClaims, error) {
	set, err := fetchJWKS(ctx, r.jwksURI, false)
	if err != nil {
		return nil, err
	}
	claims, err := parseIDToken(r, idToken, set)
	if err == nil || !(errors.Is(err, jwt.ErrTokenUnverifiable) || errors.Is(err, jwt.ErrTokenSignatureInvalid)) {
		return claims, err
	}
	fresh, ferr := fetchJWKS(ctx, r.jwksURI, true)
	if ferr != nil || fresh == set {
		return nil, err
	}
	return parseIDToken(r, idToken, fresh)
}

func parseIDToken(r *resolvedProvider, idToken string, set *jose.JSONWebKeySet) (jwt.MapClaims, error) {
	keyfunc := func(t *jwt.Token) (interface{}, error) {
		kid, _ := t.Header["kid"].(string)
		keys := signingKeys(set, kid)
		if len(keys) == 0 {
			return nil, fmt.Errorf("no unique signing key for kid %q", kid)
		}
		return keys[0].Key, nil
	}

	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(idToken, claims, keyfunc,
		jwt.WithValidMethods(r.signingAlgs),
		jwt.WithAudience(r.provider.ClientID),
		jwt.WithIssuer(r.issuer),
		jwt.WithExpirationRequired(), // OIDC Core §2 makes exp mandatory.
		jwt.WithIssuedAt(),           // reject tokens whose iat is in the future.
	)
	if err != nil {
		return nil, err
	}
	return claims, nil
}

// useClientSecretBasic reports whether the token request authenticates with
// client_secret_basic. OIDC Discovery 1.0 §3 makes it the default when the
// provider lists no methods.
func useClientSecretBasic(supported []string) bool {
	return len(supported) == 0 || slices.Contains(supported, "client_secret_basic")
}

// signingKeys returns the JWKS keys for kid. A token without kid is accepted
// only when the set holds exactly one signing key (OIDC Core 1.0 §10.1).
func signingKeys(set *jose.JSONWebKeySet, kid string) []jose.JSONWebKey {
	if kid != "" {
		return set.Key(kid)
	}
	var keys []jose.JSONWebKey
	for _, k := range set.Keys {
		if k.Use == "" || k.Use == "sig" {
			keys = append(keys, k)
		}
	}
	if len(keys) != 1 {
		return nil
	}
	return keys
}

// normalizeUser maps OIDC/OAuth2 claims to a user identity using the provider's
// configured claim precedence (p.UsernameClaims etc.), falling back to standard
// OIDC claims. Keeping the claim names in config (service_conf) lets a
// deployment point at a provider-specific id claim without any code change.
//
//   - email    = first non-empty of EmailClaims    (default: email)
//   - username = first non-empty of UsernameClaims (default: username,
//     preferred_username, sub), else the email local-part
//   - nickname = first non-empty of NicknameClaims (default: nickname, name),
//     else username
//   - avatar   = first non-empty of AvatarClaims   (default: avatar_url, picture)
func normalizeUser(claims map[string]interface{}, p *config.OAuthProvider) *normalizedUser {
	get := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := claims[k]; ok {
				if sv, ok := v.(string); ok && sv != "" {
					return sv
				}
			}
		}
		return ""
	}
	orDefault := func(configured []string, def ...string) []string {
		if len(configured) > 0 {
			return configured
		}
		return def
	}

	var usernameClaims, emailClaims, nicknameClaims, avatarClaims []string
	if p != nil {
		usernameClaims, emailClaims = p.UsernameClaims, p.EmailClaims
		nicknameClaims, avatarClaims = p.NicknameClaims, p.AvatarClaims
	}
	usernameClaims = orDefault(usernameClaims, "username", "preferred_username", "sub")
	emailClaims = orDefault(emailClaims, "email")
	nicknameClaims = orDefault(nicknameClaims, "nickname", "name")
	avatarClaims = orDefault(avatarClaims, "avatar_url", "picture")

	email := get(emailClaims...)
	username := get(usernameClaims...)
	if username == "" && email != "" {
		if i := strings.Index(email, "@"); i > 0 {
			username = email[:i]
		} else {
			username = email
		}
	}
	nickname := get(nicknameClaims...)
	if nickname == "" {
		nickname = username
	}
	avatar := get(avatarClaims...)

	return &normalizedUser{
		Email: email,
		// email_verified covers only the address in the standard email claim.
		EmailVerified: getBool(claims, "email_verified") && email == get("email"),
		Subject:       get("sub"),
		Username:      username,
		Nickname:      nickname,
		Avatar:        avatar,
	}
}

// getBool reads a claim that may be encoded as a JSON bool or as the strings
// "true"/"false" (some IdPs serialize email_verified as a string).
func getBool(claims map[string]interface{}, key string) bool {
	switch v := claims[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

// ---------------------------------------------------------------------------
// user provisioning
// ---------------------------------------------------------------------------

// upsertOAuthUser rotates the access token for an existing user (keyed by
// email) or provisions a brand-new user+tenant for a first-time SSO login.
func (s *UserService) upsertOAuthUser(ctx context.Context, channel string, info *normalizedUser) (*entity.User, bool, common.ErrorCode, error) {
	// Account-takeover guard: an SSO login is matched to an account by email, so
	// an unverified email must not be trusted. Some IdPs let a user set an
	// arbitrary email without verifying it; honoring that would let an attacker
	// take over any existing account (incl. a superuser) by claiming its email.
	// Require email_verified=true, unless the provider is explicitly marked
	// trusted-for-email (trust_email_verified): an institutionally-controlled
	// IdP that may omit the claim.
	if !info.EmailVerified {
		prov := server.GetConfig().GetOAuthConfig().Providers[channel]
		if prov == nil || !prov.TrustEmailVerified {
			return nil, false, common.CodeForbidden, fmt.Errorf("identity provider did not return a verified email")
		}
	}

	existing, err := s.userDAO.GetByEmail(ctx, dao.DB, info.Email)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, common.CodeServerError, fmt.Errorf("lookup user by email: %w", err)
	}
	if existing != nil {
		// Accent-insensitive database collations also match a different address.
		if common.NormalizeEmail(existing.Email) != common.NormalizeEmail(info.Email) {
			return nil, false, common.CodeForbidden, fmt.Errorf("identity email does not exactly match the account email")
		}
		if existing.IsActive == "0" || existing.Status == nil || *existing.Status != "1" {
			return nil, false, common.CodeForbidden, errOAuthUserDisabled
		}
		if code, err := validateLoginTenant(ctx, existing); err != nil {
			return nil, false, code, err
		}
		user, code, err := completeLogin(ctx, existing, common.CodeForbidden, errOAuthUserDisabled,
			"id = ? AND is_active <> ? AND status = ?", existing.ID, "0", "1")
		return user, false, code, err
	}

	// EnableRegister() gates password self-signup only; an identity vouched for
	// by a configured IdP is provisioned on first login.
	user, code, err := s.provisionOAuthUser(ctx, channel, info)
	return user, err == nil, code, err
}

// provisionOAuthUser creates the account for a first-time SSO login.
func (s *UserService) provisionOAuthUser(ctx context.Context, channel string, info *normalizedUser) (*entity.User, common.ErrorCode, error) {
	email := common.NormalizeEmail(info.Email)
	if !common.IsValidEmail(email) {
		return nil, common.CodeDataError, fmt.Errorf("identity provider returned an invalid email address")
	}
	nickname, err := oauthNickname(info, email)
	if err != nil {
		return nil, common.CodeDataError, err
	}
	var avatar *string
	if info.Avatar != "" {
		avatar = &info.Avatar
	}
	return s.createUserAccount(ctx, email, nickname, nil, avatar, channel)
}

// oauthNickname returns the first of the nickname, the username and the email
// local part that is a valid nickname.
func oauthNickname(info *normalizedUser, email string) (string, error) {
	localPart, _, _ := strings.Cut(email, "@")
	var err error
	for _, name := range []string{info.Nickname, info.Username, localPart} {
		name = strings.TrimSpace(name)
		if err = common.ValidateNameRunes(name, common.NicknameLimit); err == nil {
			return name, nil
		}
	}
	return "", err
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

var errOAuthUserDisabled = errors.New("user is disabled")

func oauthStateKey(channel, state string) string {
	return fmt.Sprintf("oauth_state:%s:%s", channel, state)
}

// httpGet performs a GET with oauthHTTPClient and returns the body of a 200
// response, read through readProviderBody.
func httpGet(ctx context.Context, rawURL string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readProviderBody(resp)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rawURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s returned %d", rawURL, resp.StatusCode)
	}
	return body, nil
}

// readProviderBody reads the complete response body and fails on a read error
// or a body larger than oauthMaxBodyBytes.
func readProviderBody(resp *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, oauthMaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > oauthMaxBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", oauthMaxBodyBytes)
	}
	return body, nil
}
