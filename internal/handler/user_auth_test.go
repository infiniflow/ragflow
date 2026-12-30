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

package handler

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestOAuthCallbackProviderErrorIsNotReflected checks that an IdP error
// redirect carries only a fixed error code and that the response clears the
// single-use state cookie.
func TestOAuthCallbackProviderErrorIsNotReflected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/api/v1/auth/oauth/:channel/callback", (&UserHandler{}).OAuthChannelCallback)

	cases := map[string]string{
		"access_denied":         "/login?error=sso_cancelled",
		"call+0800+now+account": "/login?error=sso_failed",
	}
	for idpErr, wantLocation := range cases {
		req := httptest.NewRequest(http.MethodGet,
			"/api/v1/auth/oauth/oidc/callback?error="+idpErr+"&error_description=account+locked", nil)
		req.AddCookie(&http.Cookie{Name: oauthStateCookieName("oidc"), Value: "state-A"})
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		if rec.Code != http.StatusFound {
			t.Fatalf("%s: status = %d, want %d", idpErr, rec.Code, http.StatusFound)
		}
		if got := rec.Header().Get("Location"); got != wantLocation {
			t.Errorf("%s: Location = %q, want %q", idpErr, got, wantLocation)
		}
		cleared := false
		for _, c := range rec.Result().Cookies() {
			if c.Name == oauthStateCookieName("oidc") && c.MaxAge < 0 {
				cleared = true
			}
		}
		if !cleared {
			t.Errorf("%s: state cookie not cleared; Set-Cookie = %q", idpErr,
				strings.Join(rec.Header().Values("Set-Cookie"), " | "))
		}
	}
}

func TestSSOCookiesAreSecureOverTLS(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, proto string
		tls         *tls.ConnectionState
		want        bool
	}{
		{"forwarded https", "https", nil, true},
		{"forwarded http", "http", nil, false},
		{"plain http", "", nil, false},
		{"direct TLS", "", &tls.ConnectionState{}, true},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Request.Header.Set("X-Forwarded-Proto", tc.proto)
		c.Request.TLS = tc.tls
		setOAuthStateCookie(c, "oidc", "state", 60)
		setOAuthAuthCookie(c, "token")
		cookies := rec.Result().Cookies()
		if len(cookies) != 2 {
			t.Fatalf("got %d cookies, want 2", len(cookies))
		}
		for _, cookie := range cookies {
			if cookie.Secure != tc.want {
				t.Errorf("%s: %s Secure = %v, want %v", tc.name, cookie.Name, cookie.Secure, tc.want)
			}
		}
	}
}
