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

package router

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"

	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/handler"
	"ragflow/internal/server"
	"ragflow/internal/service"
	"ragflow/internal/testutil"
)

const (
	flowClientID     = "flow-client"
	flowClientSecret = "flow-secret"
	flowRedisPass    = "flow-redis-pass"
)

// startFlowIdP serves discovery, JWKS, token and userinfo for one user. The
// token endpoint accepts only the client credentials as HTTP Basic auth.
func startFlowIdP(t *testing.T, email string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	var base string
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                 base,
			"authorization_endpoint": base + "/authorize",
			"token_endpoint":         base + "/token",
			"userinfo_endpoint":      base + "/userinfo",
			"jwks_uri":               base + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if id, secret, ok := r.BasicAuth(); !ok || id != flowClientID || secret != flowClientSecret || r.PostFormValue("code") == "" {
			http.Error(w, "invalid client", http.StatusUnauthorized)
			return
		}
		idToken, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": base, "aud": flowClientID, "sub": "flow-sub",
			"email": email, "email_verified": true, "name": "Flow User",
			"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(),
		}).SignedString(key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"access_token": "idp-access", "id_token": idToken, "token_type": "Bearer"})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer idp-access" {
			http.Error(w, "bad bearer", http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]any{"sub": "flow-sub", "email": email, "email_verified": true})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	base = ts.URL
	return base
}

// flowRedis lives as long as the process because kvrocks.Init connects its
// global client only once.
var flowRedis = sync.OnceValues(miniredis.Run)

// setupFlowBackend points the global config, Kvrocks client and database at
// in-process fakes and registers the community SSO routes on a gin engine.
func setupFlowBackend(t *testing.T, issuer string) *gin.Engine {
	t.Helper()
	mr, err := flowRedis()
	if err != nil {
		t.Fatalf("start miniredis: %v", err)
	}
	mr.RequireAuth(flowRedisPass)

	cfgPath := filepath.Join(t.TempDir(), "service_conf.yaml")
	cfg := fmt.Sprintf(`general:
  cache_engine: kvrocks
kvrocks:
  db: 1
  password: '%s'
  host: '%s'
oauth:
  oidc:
    display_name: "Flow SSO"
    client_id: "%s"
    client_secret: "%s"
    issuer: "%s"
    redirect_uri: "https://ragflow.example.com/api/v1/auth/oauth/oidc/callback"
`, flowRedisPass, mr.Addr(), flowClientID, flowClientSecret, issuer)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := server.Init(cfgPath); err != nil {
		t.Fatalf("server.Init: %v", err)
	}
	if err := kvrocks.Init(context.Background()); err != nil {
		t.Fatalf("kvrocks.Init: %v", err)
	}

	db, sqlDB := testutil.OpenSQLite(t)
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.File{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	userHandler := handler.NewUserHandler(service.NewUserService(), service.NewUserTenantService())
	RegisterEENoAuthRouter(engine, engine.Group("/api/v1"), &Router{userHandler: userHandler})
	return engine
}

func serve(engine *gin.Engine, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func responseCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// initiateLogin starts an SSO login and returns the state cookie, whose value
// matches the state sent to the IdP.
func initiateLogin(t *testing.T, engine *gin.Engine) *http.Cookie {
	t.Helper()
	rec := serve(engine, "/api/v1/auth/login/oidc")
	if rec.Code != http.StatusFound {
		t.Fatalf("login: status=%d body=%s", rec.Code, rec.Body.String())
	}
	authURL, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || !strings.HasSuffix(authURL.Path, "/authorize") {
		t.Fatalf("login redirect = %q", rec.Header().Get("Location"))
	}
	state := authURL.Query().Get("state")
	stateCookie := responseCookie(rec, "ragflow_oauth_state_oidc")
	if state == "" || stateCookie == nil || stateCookie.Value != state {
		t.Fatalf("state %q does not match state cookie %+v", state, stateCookie)
	}
	if got := authURL.Query().Get("redirect_uri"); got != "https://ragflow.example.com/api/v1/auth/oauth/oidc/callback" {
		t.Fatalf("redirect_uri = %q", got)
	}
	return stateCookie
}

// serveCallback sends the IdP callback with the extra parameters real
// providers append.
func serveCallback(engine *gin.Engine, stateCookie *http.Cookie) *httptest.ResponseRecorder {
	return serve(engine, "/api/v1/auth/oauth/oidc/callback?code=c1&state="+url.QueryEscape(stateCookie.Value)+
		"&session_state=abc&iss="+url.QueryEscape("https://idp.example.com"), stateCookie)
}

// completeCallback finishes a login and returns the session token from the
// auth cookie.
func completeCallback(t *testing.T, engine *gin.Engine, stateCookie *http.Cookie) string {
	t.Helper()
	rec := serveCallback(engine, stateCookie)
	// The exact match also proves that the redirect does not carry the token.
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?sso_login=1" {
		t.Fatalf("callback: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if cleared := responseCookie(rec, "ragflow_oauth_state_oidc"); cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("state cookie not cleared: %+v", cleared)
	}
	authCookie := responseCookie(rec, "ragflow_auth")
	if authCookie == nil || authCookie.Value == "" || authCookie.HttpOnly {
		t.Fatalf("auth cookie = %+v, want a value readable by the SPA", authCookie)
	}
	return authCookie.Value
}

// assertAuthenticates checks that token, which the SPA sends as the
// Authorization header, resolves to the account with the given email.
func assertAuthenticates(t *testing.T, userService *service.UserService, token, email string) {
	t.Helper()
	identity, _, err := userService.ResolveAccessToken(context.Background(), token)
	if err != nil || identity.User.Email != email {
		t.Fatalf("token from cookie does not authenticate: identity=%+v err=%v", identity, err)
	}
}

// TestOIDCLoginFlowOverHTTP drives the browser side of an SSO login through
// the registered routes: channel list, login redirect, IdP callback, the
// session cookie, replay, and session rotation.
func TestOIDCLoginFlowOverHTTP(t *testing.T) {
	const email = "flow@example.com"
	engine := setupFlowBackend(t, startFlowIdP(t, email))
	userService := service.NewUserService()

	rec := serve(engine, "/api/v1/auth/login/channels")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"channel":"oidc"`) {
		t.Fatalf("channels: status=%d body=%s", rec.Code, rec.Body.String())
	}

	stateCookie := initiateLogin(t, engine)
	first := completeCallback(t, engine, stateCookie)
	assertAuthenticates(t, userService, first, email)

	// The state is single-use: replaying the callback is rejected.
	if got := serveCallback(engine, stateCookie).Header().Get("Location"); got != "/login?error=sso_session_expired" {
		t.Fatalf("replayed callback location = %q", got)
	}

	// A second login rotates the session; the first token stops working.
	second := completeCallback(t, engine, initiateLogin(t, engine))
	if second == first {
		t.Fatal("second login did not rotate the session token")
	}
	if _, _, err := userService.ResolveAccessToken(context.Background(), first); err == nil {
		t.Fatal("first session token still valid after a new login")
	}
	assertAuthenticates(t, userService, second, email)
}
