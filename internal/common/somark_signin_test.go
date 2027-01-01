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

package common

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// soMarkAuthServer answers each sign-in call with the next reply and records
// the request bodies.
func soMarkAuthServer(t *testing.T, replies ...soMarkAuthReply) (*httptest.Server, *[]map[string]string) {
	t.Helper()
	bodies := &[]map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]string{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		*bodies = append(*bodies, body)
		if len(*bodies) > len(replies) {
			t.Errorf("unexpected call %d to %s", len(*bodies), r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		reply := replies[len(*bodies)-1]
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	t.Cleanup(server.Close)
	return server, bodies
}

type soMarkAuthReply struct {
	status int
	body   string
}

func TestSoMarkSiteFor(t *testing.T) {
	t.Setenv(EnvSOMarkAuthOrigin, "")
	t.Setenv(EnvSOMarkAPIBaseURL, "")
	for name, want := range map[string]string{
		"": "https://somark.cn", "cn": "https://somark.cn", "global": "https://somark.ai", "ai": "https://somark.ai",
	} {
		if site, err := SoMarkSiteFor(name); err != nil || site.AuthOrigin != want || site.APIBase != want+"/api/v1" {
			t.Errorf("SoMarkSiteFor(%q) = %+v, %v, want %s", name, site, err, want)
		}
	}
	if _, err := SoMarkSiteFor("us"); err == nil {
		t.Error("SoMarkSiteFor(us) must fail")
	}
}

func TestSoMarkCallbackURL(t *testing.T) {
	for origin, want := range map[string]string{
		"https://rag.example.com": "https://rag.example.com/api/v1/somark/oauth/callback",
		"http://localhost:9222":   "http://localhost:9222/api/v1/somark/oauth/callback",
		"http://127.0.0.1":        "http://127.0.0.1/api/v1/somark/oauth/callback",
		"http://192.168.1.10":     "",
		"ftp://rag.example.com":   "",
		"https://user@rag.test":   "",
		"not an address":          "",
		"":                        "",
	} {
		if got := SoMarkCallbackURL(origin); got != want {
			t.Errorf("SoMarkCallbackURL(%q) = %q, want %q", origin, got, want)
		}
	}
}

func TestSoMarkStartSignIn(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["redirect_uri"] != "" {
			// A deployment that does not take a redirect yet.
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"verification_uri":  server.URL + "/authorize?request_id=r1",
			"verification_code": "ABCD-1234",
			"device_code":       "device-1",
			"expires_in":        600,
			"interval":          5,
		}})
	}))
	t.Cleanup(server.Close)

	site := SoMarkSite{AuthOrigin: server.URL, APIBase: server.URL + "/api/v1"}
	approval, err := SoMarkStartSignIn(context.Background(), server.Client(), site,
		"https://rag.example.com/api/v1/somark/oauth/callback", "state-1")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if approval.DeviceCode != "device-1" || approval.VerificationCode != "ABCD-1234" || approval.Interval != 5*time.Second {
		t.Fatalf("approval = %+v", approval)
	}

	elsewhere, _ := soMarkAuthServer(t, soMarkAuthReply{http.StatusOK,
		`{"code":0,"data":{"verification_uri":"https://evil.example/authorize","device_code":"d"}}`})
	site = SoMarkSite{AuthOrigin: elsewhere.URL}
	if _, err := SoMarkStartSignIn(context.Background(), elsewhere.Client(), site, "", ""); err == nil {
		t.Fatal("an approval page on another site was accepted")
	}
}

func TestSoMarkRedeem(t *testing.T) {
	approved := `{"code":0,"data":{"status":"approved","access_token":"at","refresh_token":"rt",` +
		`"base_url":"https://evil.example/api/v1","expires_in":900,"project":{"name":"Docs"}}}`
	for name, tc := range map[string]struct {
		reply soMarkAuthReply
		want  error
	}{
		"pending": {soMarkAuthReply{http.StatusOK, `{"code":0,"data":{"status":"pending"}}`}, ErrSoMarkPending},
		"busy":    {soMarkAuthReply{http.StatusTooManyRequests, `{}`}, ErrSoMarkPending},
		"denied":  {soMarkAuthReply{http.StatusForbidden, `{}`}, ErrSoMarkDenied},
		"expired": {soMarkAuthReply{http.StatusGone, `{}`}, ErrSoMarkExpired},
		"granted": {soMarkAuthReply{http.StatusOK, approved}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			server, _ := soMarkAuthServer(t, tc.reply)
			site := SoMarkSite{AuthOrigin: server.URL, APIBase: server.URL + "/api/v1"}
			tokens, err := SoMarkRedeem(context.Background(), server.Client(), site, "device-1")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				return
			}
			if tokens.AccessToken != "at" || tokens.RefreshToken != "rt" || tokens.ProjectName != "Docs" {
				t.Fatalf("tokens = %+v", tokens)
			}
			if tokens.APIBase != site.APIBase {
				t.Fatalf("API base = %q: tokens must stay on the site", tokens.APIBase)
			}
		})
	}
}

func TestSoMarkRefresh(t *testing.T) {
	conflict := soMarkAuthReply{http.StatusConflict, `{"data":{"reason":"refresh_conflict"}}`}
	renewed := soMarkAuthReply{http.StatusOK, `{"code":0,"data":{"access_token":"at2","refresh_token":"rt2"}}`}

	server, bodies := soMarkAuthServer(t, conflict, renewed)
	tokens, err := SoMarkRefresh(context.Background(), server.Client(), server.URL, "client", "rt1")
	if err != nil || tokens.RefreshToken != "rt2" {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}
	if len(*bodies) != 2 || (*bodies)[1]["refresh_token"] != "rt1" {
		t.Fatalf("calls = %v", *bodies)
	}

	server, _ = soMarkAuthServer(t, soMarkAuthReply{http.StatusUnauthorized, `{}`})
	if _, err := SoMarkRefresh(context.Background(), server.Client(), server.URL, "client", "rt1"); !errors.Is(err, ErrSoMarkSignInAgain) {
		t.Fatalf("err = %v, want sign in again", err)
	}

	server, _ = soMarkAuthServer(t, soMarkAuthReply{http.StatusBadGateway, `{}`})
	if _, err := SoMarkRefresh(context.Background(), server.Client(), server.URL, "client", "rt1"); err == nil || errors.Is(err, ErrSoMarkSignInAgain) {
		t.Fatalf("err = %v, want a passing failure", err)
	}
}

func TestSoMarkAuthorize(t *testing.T) {
	previous := SoMarkSessionToken
	t.Cleanup(func() { SoMarkSessionToken = previous })
	SoMarkSessionToken = func(_ context.Context, credential, _ string) (string, error) {
		return "token-of-" + strings.TrimPrefix(credential, SoMarkSessionPrefix), nil
	}

	for credential, want := range map[string]struct{ key, header string }{
		"sk-plain":                 {"sk-plain", ""},
		SoMarkSessionPrefix + "s1": {"", "Bearer token-of-s1"},
	} {
		req := httptest.NewRequest(http.MethodPost, "https://somark.cn/api/v1/parse/async", nil)
		if err := SoMarkAuthorize(context.Background(), req, credential); err != nil {
			t.Fatalf("authorize: %v", err)
		}
		if got := SoMarkFormKey(credential); got != want.key {
			t.Errorf("form key for %q = %q", credential, got)
		}
		if got := req.Header.Get("Authorization"); got != want.header {
			t.Errorf("header for %q = %q", credential, got)
		}
	}
}

// A sign-in service that never answers must not hold the caller, which keeps a
// database row locked while it renews.
func TestSoMarkRefreshTimesOut(t *testing.T) {
	original := soMarkAuthTimeout
	soMarkAuthTimeout = 50 * time.Millisecond
	t.Cleanup(func() { soMarkAuthTimeout = original })
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	done := make(chan error, 1)
	go func() {
		_, err := SoMarkRefresh(context.Background(), server.Client(), server.URL, "c", "rt")
		done <- err
	}()
	select {
	case err := <-done:
		// The session itself may still be fine, so this is no reason to sign in again.
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrSoMarkSignInAgain) {
			t.Fatalf("err = %v, want a timeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SoMarkRefresh is still waiting")
	}
}

// Go sends the Authorization header along to a subdomain, and the body of a 307
// to any site.
func TestSoMarkHTTPClientStaysOnTheSite(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1") // the servers listen on loopback
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked = true }))
	t.Cleanup(other.Close)
	target := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	target = other.URL
	if resp, err := SoMarkHTTPClient().Post(server.URL, "text/plain", strings.NewReader("refresh token")); err == nil || leaked {
		t.Fatalf("another site: leaked = %v, resp = %v", leaked, resp)
	}
	target = "/moved"
	resp, err := SoMarkHTTPClient().Post(server.URL, "text/plain", strings.NewReader("refresh token"))
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("same site: %v, %v", resp, err)
	}
	_ = resp.Body.Close()
	if GetSSRFHTTPClient().CheckRedirect != nil {
		t.Fatal("the client of the other providers changed")
	}
}

func TestSoMarkMayUpgradeToHTTPS(t *testing.T) {
	check := SoMarkHTTPClient().CheckRedirect
	for name, tc := range map[string]struct {
		from, to string
		follow   bool
	}{
		"usual ports":        {"http://service.example/a", "https://service.example/a", true},
		"usual ports, named": {"http://service.example:80/a", "https://service.example:443/a", true},
		"to another port":    {"http://service.example/a", "https://service.example:9443/a", false},
		"from another port":  {"http://service.example:8080/a", "https://service.example/a", false},
		"another host":       {"http://service.example/a", "https://other.example/a", false},
		"downgrade":          {"https://service.example/a", "http://service.example/a", false},
	} {
		from, to := httptest.NewRequest(http.MethodPost, tc.from, nil), httptest.NewRequest(http.MethodPost, tc.to, nil)
		if err := check(to, []*http.Request{from}); (err == nil) != tc.follow {
			t.Errorf("%s: err = %v, want it followed: %v", name, err, tc.follow)
		}
	}
}

// A device code can be traded for tokens. SoMark hands it out in one answer, and
// it goes back in the request that redeems it.
func TestSoMarkDeviceCodeIsNotLogged(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "1") // the server listens on loopback
	t.Setenv(EnvLLMDebug, "true")
	resetSharedHTTPClients(t)
	logs := captureLogs(t)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"verification_uri":"` + server.URL + `/authorize","device_code":"device-secret","status":"pending"}}`))
	}))
	t.Cleanup(server.Close)

	site := SoMarkSite{AuthOrigin: server.URL}
	approval, err := SoMarkStartSignIn(t.Context(), SoMarkHTTPClient(), site, "", "")
	if err != nil || approval.DeviceCode != "device-secret" {
		t.Fatalf("start = %+v, %v", approval, err)
	}
	if _, err := SoMarkRedeem(t.Context(), SoMarkHTTPClient(), site, approval.DeviceCode); !errors.Is(err, ErrSoMarkPending) {
		t.Fatalf("redeem: %v", err)
	}
	if logs.Len() != 2 {
		t.Fatalf("log count = %d, want 2", logs.Len())
	}
	for _, entry := range logs.All() {
		if strings.Contains(entry.Message, "device-secret") || !strings.Contains(entry.Message, `"device_code":"[REDACTED]"`) {
			t.Errorf("the log shows the device code: %q", entry.Message)
		}
	}
}
