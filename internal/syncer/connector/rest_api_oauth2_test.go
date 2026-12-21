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

package connector

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// restAPIOAuth2TokenServer is a fake OAuth 2.0 token endpoint that issues
// tok-1, tok-2, ... and records every token request it receives.
type restAPIOAuth2TokenServer struct {
	*httptest.Server
	mu        sync.Mutex
	forms     []url.Values
	basicAuth []string
}

func newRestAPIOAuth2TokenServer(t *testing.T, expiresIn string) *restAPIOAuth2TokenServer {
	t.Helper()
	ts := &restAPIOAuth2TokenServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("token request method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Errorf("token request Content-Type = %q", got)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse token form: %v", err)
		}
		ts.mu.Lock()
		ts.forms = append(ts.forms, r.PostForm)
		ts.basicAuth = append(ts.basicAuth, r.Header.Get("Authorization"))
		n := len(ts.forms)
		ts.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		body := fmt.Sprintf(`{"access_token":"tok-%d","token_type":"Bearer"`, n)
		if expiresIn != "" {
			body += `,"expires_in":` + expiresIn
		}
		w.Write([]byte(body + "}"))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *restAPIOAuth2TokenServer) requests() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.forms)
}

// restAPIOAuth2APIServer records the Authorization header of every request and
// answers 401 for any token listed in rejected.
func restAPIOAuth2APIServer(t *testing.T, rejected ...string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		seen = append(seen, auth)
		mu.Unlock()
		for _, tok := range rejected {
			if auth == "Bearer "+tok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"items": [{"id": "1", "title": "t"}]}`))
	}))
	t.Cleanup(server.Close)
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func restAPIOAuth2Config(apiURL, tokenURL string, authConfig map[string]any) map[string]any {
	cfg := map[string]any{"token_url": tokenURL}
	for k, v := range authConfig {
		cfg[k] = v
	}
	return map[string]any{
		"url":            apiURL,
		"content_fields": "title",
		"auth_type":      "oauth2_client_credentials",
		"auth_config":    cfg,
		"credentials":    map[string]any{"client_id": "my id", "client_secret": "s3cr&t"},
	}
}

func TestRestAPIOAuth2FetchesAndCachesToken(t *testing.T) {
	withRestAPITestHooks(t)
	tokens := newRestAPIOAuth2TokenServer(t, "3600")
	api, seen := restAPIOAuth2APIServer(t)

	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL+"/oauth/token", map[string]any{
		"scope":        "read:all",
		"token_params": "audience=https://api.example.com\ngrant_type=password",
	}))
	for i := 0; i < 2; i++ {
		if _, err := c.fetchPage(t.Context(), nil); err != nil {
			t.Fatalf("fetchPage %d: %v", i, err)
		}
	}

	if got := tokens.requests(); got != 1 {
		t.Fatalf("token requests = %d, want 1 (token must be cached)", got)
	}
	form := tokens.forms[0]
	want := map[string]string{
		"grant_type":    "client_credentials",
		"client_id":     "my id",
		"client_secret": "s3cr&t",
		"scope":         "read:all",
		"audience":      "https://api.example.com",
	}
	for k, v := range want {
		if got := form.Get(k); got != v {
			t.Fatalf("token form %s = %q, want %q", k, got, v)
		}
	}
	if tokens.basicAuth[0] != "" {
		t.Fatalf("client_secret_post must not send basic auth, got %q", tokens.basicAuth[0])
	}
	if got := seen(); len(got) != 2 || got[0] != "Bearer tok-1" || got[1] != "Bearer tok-1" {
		t.Fatalf("API Authorization headers = %q, want two Bearer tok-1", got)
	}
}

func TestRestAPIOAuth2TokenReplacesCustomAuthorizationHeader(t *testing.T) {
	withRestAPITestHooks(t)
	tokens := newRestAPIOAuth2TokenServer(t, "3600")
	api, seen := restAPIOAuth2APIServer(t)

	cfg := restAPIOAuth2Config(api.URL, tokens.URL, nil)
	cfg["headers"] = "authorization=Bearer stale\nX-Trace=1"
	c := mustRestAPIConnector(t, cfg)
	// Header map iteration order is random; repeat so a stale value cannot win by chance.
	for i := 0; i < 20; i++ {
		if _, err := c.fetchPage(t.Context(), nil); err != nil {
			t.Fatalf("fetchPage %d: %v", i, err)
		}
	}
	for i, got := range seen() {
		if got != "Bearer tok-1" {
			t.Fatalf("request %d Authorization = %q, want Bearer tok-1", i, got)
		}
	}
}

func TestRestAPIOAuth2ClientSecretBasic(t *testing.T) {
	withRestAPITestHooks(t)
	tokens := newRestAPIOAuth2TokenServer(t, "3600")
	api, _ := restAPIOAuth2APIServer(t)

	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, map[string]any{
		"client_auth_method": "basic",
		"token_params":       "client_id=other\nclient_secret=other\nresource=r1",
	}))
	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	req, _ := http.NewRequest(http.MethodPost, tokens.URL, nil)
	req.Header.Set("Authorization", tokens.basicAuth[0])
	user, pass, ok := req.BasicAuth()
	if !ok {
		t.Fatalf("token request has no basic auth: %q", tokens.basicAuth[0])
	}
	// RFC 6749 section 2.3.1: client_id and client_secret are form-encoded
	// before they are placed in the Basic header.
	if user != "my+id" || pass != "s3cr%26t" {
		t.Fatalf("basic auth = %q/%q, want form-encoded my+id/s3cr%%26t", user, pass)
	}
	form := tokens.forms[0]
	if form.Has("client_id") || form.Has("client_secret") {
		t.Fatalf("client_secret_basic must not send credentials in the body: %v", form)
	}
	if got := form.Get("resource"); got != "r1" {
		t.Fatalf("token form resource = %q, want r1 (other token params are kept)", got)
	}
}

func TestRestAPIOAuth2RefreshesBeforeExpiry(t *testing.T) {
	withRestAPITestHooks(t)
	tokens := newRestAPIOAuth2TokenServer(t, "300")
	api, seen := restAPIOAuth2APIServer(t)

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
	c.now = func() time.Time { return now }

	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	now = now.Add(200 * time.Second)
	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	if got := tokens.requests(); got != 1 {
		t.Fatalf("token requests = %d, want 1 while the token is still fresh", got)
	}
	now = now.Add(70 * time.Second) // 30s before expiry: inside the refresh window
	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	if got := tokens.requests(); got != 2 {
		t.Fatalf("token requests = %d, want 2 after nearing expiry", got)
	}
	if got := seen(); got[len(got)-1] != "Bearer tok-2" {
		t.Fatalf("last Authorization = %q, want Bearer tok-2", got[len(got)-1])
	}
}

func TestRestAPIOAuth2RetriesOnceOnUnauthorized(t *testing.T) {
	withRestAPITestHooks(t)

	t.Run("new token succeeds", func(t *testing.T) {
		tokens := newRestAPIOAuth2TokenServer(t, "3600")
		api, seen := restAPIOAuth2APIServer(t, "tok-1")
		c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
		if _, err := c.fetchPage(t.Context(), nil); err != nil {
			t.Fatalf("fetchPage: %v", err)
		}
		if got := tokens.requests(); got != 2 {
			t.Fatalf("token requests = %d, want 2", got)
		}
		if got := seen(); len(got) != 2 || got[0] != "Bearer tok-1" || got[1] != "Bearer tok-2" {
			t.Fatalf("API Authorization headers = %q", got)
		}
	})

	t.Run("new token also rejected", func(t *testing.T) {
		tokens := newRestAPIOAuth2TokenServer(t, "3600")
		api, seen := restAPIOAuth2APIServer(t, "tok-1", "tok-2", "tok-3")
		c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
		_, err := c.fetchPage(t.Context(), nil)
		var credErr *ConnectorMissingCredentialError
		if !errors.As(err, &credErr) || !strings.Contains(err.Error(), "status 401") {
			t.Fatalf("err = %v, want authentication failure", err)
		}
		if got := tokens.requests(); got != 2 {
			t.Fatalf("token requests = %d, want 2 (one retry only)", got)
		}
		if got := len(seen()); got != 2 {
			t.Fatalf("API requests = %d, want 2", got)
		}
	})
}

func TestRestAPIOAuth2TokenEndpointErrors(t *testing.T) {
	withRestAPITestHooks(t)
	api, seen := restAPIOAuth2APIServer(t)

	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{
			name: "rejected client",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"error":"invalid_client","error_description":"Client authentication failed"}`))
			},
			want: "HTTP 401: Client authentication failed",
		},
		{
			name: "missing access token",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(`{"token_type":"Bearer"}`))
			},
			want: "no access_token",
		},
		{
			name: "unsupported token type",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(`{"access_token":"tok","token_type":"DPoP"}`))
			},
			want: `unsupported token_type "DPoP"`,
		},
		{
			name: "cross-origin redirect",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://example.com/token", http.StatusTemporaryRedirect)
			},
			want: "must not redirect",
		},
		{
			name: "same-origin redirect",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/other-token", http.StatusFound)
			},
			want: "must not redirect",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			var mu sync.Mutex
			tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				mu.Unlock()
				tt.handler(w, r)
			}))
			defer tokens.Close()
			c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
			_, err := c.fetchPage(t.Context(), nil)
			var credErr *ConnectorMissingCredentialError
			if !errors.As(err, &credErr) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want credential error containing %q", err, tt.want)
			}
			mu.Lock()
			defer mu.Unlock()
			if calls != 1 {
				t.Fatalf("token endpoint calls = %d, want 1 (credential errors are not retried)", calls)
			}
		})
	}
	if got := len(seen()); got != 0 {
		t.Fatalf("API requests = %d, want 0 without a token", got)
	}
}

func TestRestAPIOAuth2AcceptsBearerTokenType(t *testing.T) {
	withRestAPITestHooks(t)
	for name, body := range map[string]string{
		"lowercase bearer": `{"access_token":"tok","token_type":"bearer"}`,
		"no token_type":    `{"access_token":"tok"}`,
	} {
		t.Run(name, func(t *testing.T) {
			api, seen := restAPIOAuth2APIServer(t)
			tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(body))
			}))
			defer tokens.Close()
			c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
			if _, err := c.fetchPage(t.Context(), nil); err != nil {
				t.Fatalf("fetchPage: %v", err)
			}
			if got := seen(); len(got) != 1 || got[0] != "Bearer tok" {
				t.Fatalf("API Authorization headers = %q, want [\"Bearer tok\"]", got)
			}
		})
	}
}

func TestRestAPIOAuth2ConfigValidation(t *testing.T) {
	withRestAPITestHooks(t)

	base := func(authConfig map[string]any, creds map[string]any) map[string]any {
		cfg := map[string]any{
			"url":            "https://example.com/items",
			"content_fields": "title",
			"auth_type":      "oauth2_client_credentials",
			"auth_config":    authConfig,
		}
		if creds != nil {
			cfg["credentials"] = creds
		}
		return cfg
	}
	creds := map[string]any{"client_id": "id", "client_secret": "secret"}

	_, err := NewRestAPIConnector(base(map[string]any{"token_url": "http://10.0.0.1/token"}, creds))
	var valErr *ConnectorValidationError
	if !errors.As(err, &valErr) || !strings.Contains(err.Error(), "resolves to a non-public address") {
		t.Fatalf("err = %v, want the private token_url rejected at config time", err)
	}
	if _, err := NewRestAPIConnector(base(map[string]any{"token_url": "https://example.com/token", "client_auth_method": "jwt"}, creds)); err == nil ||
		!strings.Contains(err.Error(), "client_auth_method") {
		t.Fatalf("err = %v, want unsupported client_auth_method", err)
	}

	// The client secret and the access token must not travel over plain HTTP.
	plainAPI := base(map[string]any{"token_url": "https://example.com/token"}, creds)
	plainAPI["url"] = "http://example.com/items"
	for name, cfg := range map[string]map[string]any{
		"token_url": base(map[string]any{"token_url": "http://example.com/token"}, creds),
		"url":       plainAPI,
	} {
		_, err := NewRestAPIConnector(cfg)
		if !errors.As(err, &valErr) || !strings.Contains(err.Error(), "HTTPS") {
			t.Errorf("%s over http: err = %v, want an HTTPS validation error", name, err)
		}
	}
	plainBearer := base(nil, map[string]any{"token": "secret"})
	plainBearer["url"] = "http://example.com/items"
	plainBearer["auth_type"] = "bearer"
	if _, err := NewRestAPIConnector(plainBearer); err != nil {
		t.Errorf("bearer over http: err = %v, want other auth types unchanged", err)
	}

	missing := []struct {
		name       string
		authConfig map[string]any
		creds      map[string]any
	}{
		{name: "token_url", authConfig: map[string]any{}, creds: creds},
		{name: "client_id", authConfig: map[string]any{"token_url": "https://example.com/token"}, creds: map[string]any{"client_secret": "secret"}},
		{name: "client_secret", authConfig: map[string]any{"token_url": "https://example.com/token"}, creds: map[string]any{"client_id": "id"}},
	}
	for _, tt := range missing {
		t.Run("missing "+tt.name, func(t *testing.T) {
			c := mustRestAPIConnector(t, base(tt.authConfig, tt.creds))
			err := c.Validate(t.Context())
			var credErr *ConnectorMissingCredentialError
			if !errors.As(err, &credErr) {
				t.Fatalf("Validate err = %v, want missing credential error", err)
			}
		})
	}

	ok := mustRestAPIConnector(t, base(map[string]any{"token_url": "https://example.com/token"}, creds))
	if err := ok.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Client credentials are secrets and are read from credentials only.
	inConfig := mustRestAPIConnector(t, base(map[string]any{
		"token_url":     "https://example.com/token",
		"client_id":     "id",
		"client_secret": "secret",
	}, nil))
	var credErr *ConnectorMissingCredentialError
	if err := inConfig.Validate(t.Context()); !errors.As(err, &credErr) {
		t.Fatalf("Validate err = %v, want missing credential error", err)
	}
}

func TestRestAPIOAuth2TransientTokenErrorsAreRetried(t *testing.T) {
	withRestAPITestHooks(t)
	api, seen := restAPIOAuth2APIServer(t)

	var mu sync.Mutex
	statuses := []int{http.StatusServiceUnavailable, http.StatusTooManyRequests}
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if len(statuses) > 0 {
			w.WriteHeader(statuses[0])
			statuses = statuses[1:]
			return
		}
		w.Write([]byte(`{"access_token":"tok-ok","expires_in":3600}`))
	}))
	defer tokens.Close()

	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v (503 and 429 from the token endpoint must be retried)", err)
	}
	if got := seen(); len(got) != 1 || got[0] != "Bearer tok-ok" {
		t.Fatalf("API Authorization headers = %q", got)
	}
}

func TestRestAPIOAuth2TokenWithoutExpiryIsCached(t *testing.T) {
	withRestAPITestHooks(t)
	tokens := newRestAPIOAuth2TokenServer(t, "")
	api, _ := restAPIOAuth2APIServer(t)

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
	c.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if _, err := c.fetchPage(t.Context(), nil); err != nil {
			t.Fatalf("fetchPage %d: %v", i, err)
		}
		now = now.Add(48 * time.Hour)
	}
	if got := tokens.requests(); got != 1 {
		t.Fatalf("token requests = %d, want 1 (no expires_in: reuse until the API rejects it)", got)
	}
}

func TestRestAPIOAuth2ExpiredTokenIsNotCached(t *testing.T) {
	withRestAPITestHooks(t)
	tokens := newRestAPIOAuth2TokenServer(t, "0")
	api, seen := restAPIOAuth2APIServer(t)

	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
	for i := 0; i < 2; i++ {
		if _, err := c.fetchPage(t.Context(), nil); err != nil {
			t.Fatalf("fetchPage %d: %v", i, err)
		}
	}
	if got := tokens.requests(); got != 2 {
		t.Fatalf("token requests = %d, want 2 (expires_in 0 must not be cached)", got)
	}
	if got := seen(); len(got) != 2 || got[0] != "Bearer tok-1" || got[1] != "Bearer tok-2" {
		t.Fatalf("API Authorization headers = %q", got)
	}
}

func TestRestAPIOAuth2RefreshDeadlineStartsAtRequest(t *testing.T) {
	withRestAPITestHooks(t)
	api, _ := restAPIOAuth2APIServer(t)

	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}
	var calls int
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		advance(100 * time.Second) // a slow token endpoint
		fmt.Fprintf(w, `{"access_token":"tok-%d","expires_in":300}`, n)
	}))
	defer tokens.Close()

	c := mustRestAPIConnector(t, restAPIOAuth2Config(api.URL, tokens.URL, nil))
	c.now = clock
	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	// The token was issued after t=0 and expires by t=300; the refresh deadline
	// is 240s after the request started, not 240s after the slow response.
	advance(150 * time.Second) // t=250
	if _, err := c.fetchPage(t.Context(), nil); err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("token requests = %d, want 2 at t=250", calls)
	}
}

func TestRestAPIOAuth2Lifetime(t *testing.T) {
	tests := []struct {
		raw       string
		want      time.Duration
		wantKnown bool
	}{
		{raw: ``, want: 0, wantKnown: false},
		{raw: `"soon"`, want: 0, wantKnown: false},
		{raw: `"NaN"`, want: 0, wantKnown: false},
		{raw: `3600`, want: time.Hour, wantKnown: true},
		{raw: `"3600"`, want: time.Hour, wantKnown: true},
		{raw: `1.5`, want: 1500 * time.Millisecond, wantKnown: true},
		{raw: `0`, want: 0, wantKnown: true},
		{raw: `-5`, want: 0, wantKnown: true},
		{raw: `"Inf"`, want: restAPIOAuth2MaxLifetime, wantKnown: true},
		{raw: `1e30`, want: restAPIOAuth2MaxLifetime, wantKnown: true},
		{raw: `86400`, want: restAPIOAuth2MaxLifetime, wantKnown: true},
	}
	for _, tt := range tests {
		got, known := restAPIOAuth2Lifetime([]byte(tt.raw))
		if got != tt.want || known != tt.wantKnown {
			t.Errorf("restAPIOAuth2Lifetime(%s) = %v, %v; want %v, %v", tt.raw, got, known, tt.want, tt.wantKnown)
		}
	}
}
