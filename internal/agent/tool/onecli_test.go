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

package tool

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	onecliTestToken    = "oc_agent_TTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTTT"
	onecliTestVaultKey = "vault-key-0123456789abcdef"
	onecliTestHost     = "api.example.test"
)

// onecliFake is one httptest server playing both the OneCLI API
// (/v2/agent-sessions/me) and the gateway's address route (/r/<host>/<path>).
// Its answers copy the shapes of a real OneCLI stack.
type onecliFake struct {
	server *httptest.Server

	mu           sync.Mutex
	sessionCode  string // "", "session_paused", "session_over" or "unauthenticated"
	gatewayCalls []onecliFakeCall
	apiCalls     int
	auth         []string
}

type onecliFakeCall struct {
	Method string
	Host   string
	Path   string
	Header http.Header
	Body   string
}

func newOnecliFake(t *testing.T) *onecliFake {
	t.Helper()
	fake := &onecliFake{}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *onecliFake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	code := f.sessionCode
	f.mu.Unlock()
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	writeJSON := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}

	if r.URL.Path == onecliSessionPath {
		f.mu.Lock()
		f.apiCalls++
		f.mu.Unlock()
		if token != onecliTestToken && code == "" {
			code = "unauthenticated"
		}
		if code != "" {
			writeJSON(http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": code, "message": "Invalid API key or token."}})
			return
		}
		writeJSON(http.StatusOK, map[string]any{
			"id":      "ses_1",
			"name":    "support-bot",
			"gateway": map[string]any{"address": f.server.Listener.Addr().String(), "scheme": "http"},
		})
		return
	}

	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/r/")
	if !ok {
		writeJSON(http.StatusNotFound, map[string]any{"error": map[string]any{"code": "not_found"}})
		return
	}
	host, path, _ := strings.Cut(rest, "/")
	path = "/" + path
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	if token != onecliTestToken {
		writeJSON(http.StatusUnauthorized, map[string]any{"error": "unauthenticated", "message": "Send the agent session's token as Authorization: Bearer oc_agent_..."})
		return
	}
	if host == "two-accounts.test" {
		writeJSON(http.StatusConflict, map[string]any{
			"error":    "multiple_services",
			"message":  "More than one service of this agent session serves this request. Name the one to use with the x-onecli-service-id header.",
			"services": []map[string]any{{"id": "conn_1", "label": "dana@acme.com"}, {"id": "conn_2", "label": "sam@acme.com"}},
			"header":   "x-onecli-service-id",
			"example":  "x-onecli-service-id: conn_1",
		})
		return
	}
	if host != onecliTestHost {
		link := "https://app.onecli.test/v/vault_1?add=" + host
		writeJSON(http.StatusForbidden, map[string]any{
			"error":      "no_service",
			"hostname":   host,
			"message":    "Nothing in this agent session's vault serves " + host + ". A person can add a key for it here: " + link,
			"secret_url": link,
		})
		return
	}
	f.mu.Lock()
	f.gatewayCalls = append(f.gatewayCalls, onecliFakeCall{Method: r.Method, Host: host, Path: path, Header: r.Header.Clone(), Body: string(body)})
	f.mu.Unlock()

	switch {
	case strings.HasPrefix(path, "/rate-limited"):
		// An API's own error that has the same two fields as a gateway refusal.
		writeJSON(http.StatusTooManyRequests, map[string]any{"error": "rate_limited", "message": "Try later", "retry_after": 30})
	case strings.HasPrefix(path, "/slow"):
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
		writeJSON(http.StatusOK, map[string]any{"ok": true})
	case strings.HasPrefix(path, "/big"):
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(strings.Repeat("a", 3*onecliMaxResponseBytes)))
	case strings.HasPrefix(path, "/binary"):
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(strings.Repeat("\x00\x01\x02", 100)))
	case strings.HasPrefix(path, "/reflects-session-token"):
		writeJSON(http.StatusOK, map[string]any{"you_sent": r.Header.Get("Authorization")})
	case strings.HasPrefix(path, "/upstream-error"):
		writeJSON(http.StatusInternalServerError, map[string]any{"error": map[string]any{"message": "The API's own failure."}})
	case strings.HasPrefix(path, "/shares-a-code-name"):
		writeJSON(http.StatusTooManyRequests, map[string]any{"error": "rate_limited"})
	case strings.HasPrefix(path, "/redirect"):
		w.Header().Set("Location", "http://"+f.server.Listener.Addr().String()+"/r/"+onecliTestHost+"/followed")
		w.WriteHeader(http.StatusFound)
	case strings.HasPrefix(path, "/session-paused"):
		writeJSON(http.StatusUnauthorized, map[string]any{"error": "session_paused", "message": "This agent session is paused."})
	default:
		// What the real API would see: the gateway swapped the token for the vault's key.
		writeJSON(http.StatusOK, map[string]any{
			"method":               r.Method,
			"path":                 path,
			"authorization_at_api": "Bearer " + onecliTestVaultKey,
			"x_test":               r.Header.Get("X-Test"),
			"content_type":         r.Header.Get("Content-Type"),
			"service_id":           r.Header.Get(onecliServiceIDHeader),
			"body":                 string(body),
		})
	}
}

func (f *onecliFake) calls() []onecliFakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]onecliFakeCall(nil), f.gatewayCalls...)
}

func (f *onecliFake) setSession(code string) {
	f.mu.Lock()
	f.sessionCode = code
	f.mu.Unlock()
}

// onecliLoopback stands in for the SSRF guard so the tool can reach the
// loopback httptest server. It keeps the scheme check of the real guard.
func onecliLoopback(rawURL string) (string, net.IP, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", nil, err
	}
	return u.Hostname(), net.ParseIP("127.0.0.1"), nil
}

func (f *onecliFake) tool(token string) *OneCLITool {
	return newOneCLITool(nil, token, f.server.URL, onecliLoopback)
}

func onecliRun(t *testing.T, tool *OneCLITool, args map[string]any) (onecliEnvelope, string) {
	t.Helper()
	argsJSON, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	raw, err := tool.InvokableRun(context.Background(), string(argsJSON))
	if err != nil {
		t.Fatalf("InvokableRun returned a Go error: %v", err)
	}
	var env onecliEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("result is not a JSON envelope: %v\n%s", err, raw)
	}
	return env, raw
}

func TestOneCLI_Info(t *testing.T) {
	info, err := NewOneCLITool("", "").Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != onecliToolName {
		t.Errorf("name = %q, want %q", info.Name, onecliToolName)
	}
	params, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	schemaJSON, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var schema struct {
		Properties map[string]struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		t.Fatalf("schema is not JSON: %v\n%s", err, schemaJSON)
	}
	for _, name := range []string{"method", "url", "headers", "body", "service_id"} {
		if schema.Properties[name].Type != "string" {
			t.Errorf("argument %q has type %q, want string: %s", name, schema.Properties[name].Type, schemaJSON)
		}
	}
	if len(schema.Properties) != 5 {
		t.Errorf("schema has %d arguments, want 5: %s", len(schema.Properties), schemaJSON)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "url" {
		t.Errorf("required = %v, want only url", schema.Required)
	}
	if !slices.Equal(schema.Properties["method"].Enum, onecliMethods) {
		t.Errorf("method enum = %v, want %v", schema.Properties["method"].Enum, onecliMethods)
	}
	for _, hidden := range []string{"api_key", "api_url", "session_token"} {
		if strings.Contains(string(schemaJSON), hidden) {
			t.Errorf("model-visible schema mentions node setting %q: %s", hidden, schemaJSON)
		}
	}
}

func TestOneCLI_CallGoesThroughTheGateway(t *testing.T) {
	fake := newOnecliFake(t)
	env, raw := onecliRun(t, fake.tool(onecliTestToken), map[string]any{
		"url": "https://" + onecliTestHost + "/v1/items?limit=2&q=a%20b",
	})
	if env.Error != "" || env.Status != http.StatusOK {
		t.Fatalf("status = %d, _ERROR = %q", env.Status, env.Error)
	}
	var answer map[string]any
	if err := json.Unmarshal([]byte(env.Body), &answer); err != nil {
		t.Fatalf("body is not the API's JSON: %v\n%s", err, env.Body)
	}
	if answer["method"] != "GET" || answer["path"] != "/v1/items?limit=2&q=a%20b" {
		t.Errorf("API saw %v %v", answer["method"], answer["path"])
	}
	if answer["authorization_at_api"] != "Bearer "+onecliTestVaultKey {
		t.Errorf("API did not get the vault key: %v", answer["authorization_at_api"])
	}
	if strings.Contains(raw, onecliTestToken) {
		t.Errorf("result contains the session token: %s", raw)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.auth) != 2 {
		t.Fatalf("OneCLI saw %d requests, want 2 (session lookup, gateway call)", len(fake.auth))
	}
	for _, auth := range fake.auth {
		if auth != "Bearer "+onecliTestToken {
			t.Errorf("request carried Authorization %q", auth)
		}
	}
}

func TestOneCLI_PostSendsBodyHeadersAndServiceID(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{
		"method":     "post",
		"url":        "https://" + onecliTestHost + ":8443/v1/items",
		"headers":    map[string]any{"X-Test": "1"},
		"body":       `{"name": "Dana Cohen"}`,
		"service_id": "svc_1",
	})
	// A port other than 443 is part of the upstream host, so the fake has no
	// service for it.
	if env.Status != http.StatusForbidden || !strings.Contains(env.Error, onecliTestHost+":8443") {
		t.Fatalf("status = %d, _ERROR = %q, want no_service for the host with its port", env.Status, env.Error)
	}

	env, _ = onecliRun(t, fake.tool(onecliTestToken), map[string]any{
		"method":     "post",
		"url":        "https://" + onecliTestHost + ":443/v1/items",
		"headers":    `{"X-Test": "1"}`,
		"body":       `{"name": "Dana Cohen"}`,
		"service_id": "svc_1",
	})
	if env.Error != "" || env.Status != http.StatusOK {
		t.Fatalf("status = %d, _ERROR = %q", env.Status, env.Error)
	}
	var answer map[string]any
	_ = json.Unmarshal([]byte(env.Body), &answer)
	want := map[string]any{"method": "POST", "x_test": "1", "content_type": "application/json", "service_id": "svc_1", "body": `{"name": "Dana Cohen"}`}
	for key, value := range want {
		if answer[key] != value {
			t.Errorf("%s = %v, want %v", key, answer[key], value)
		}
	}
}

func TestOneCLI_CallerContentTypeIsKept(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{
		"method":  "PUT",
		"url":     "https://" + onecliTestHost + "/v1/items/1",
		"headers": map[string]any{"content-type": "text/plain"},
		"body":    "hello",
	})
	var answer map[string]any
	_ = json.Unmarshal([]byte(env.Body), &answer)
	if answer["content_type"] != "text/plain" {
		t.Errorf("content type = %v, want text/plain", answer["content_type"])
	}
}

func TestOneCLI_RejectsBeforeAnyRequest(t *testing.T) {
	good := "https://" + onecliTestHost + "/v1/items"
	tests := []struct {
		name  string
		token string
		args  map[string]any
		want  string
	}{
		{"no token", "", map[string]any{"url": good}, "session token is required"},
		{"api key instead of a session token", "oc_key_kkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkk", map[string]any{"url": good}, "not an agent session token"},
		{"token with a line break", onecliTestToken + "\r\nX-Evil: 1", map[string]any{"url": good}, "not an agent session token"},
		{"plain http", onecliTestToken, map[string]any{"url": "http://" + onecliTestHost + "/"}, "must start with https://"},
		{"no scheme", onecliTestToken, map[string]any{"url": onecliTestHost + "/v1"}, "must start with https://"},
		{"user info", onecliTestToken, map[string]any{"url": "https://user:secret@" + onecliTestHost + "/"}, "no user name or password"},
		{"no host", onecliTestToken, map[string]any{"url": "https:///path"}, "must name a host"},
		{"IPv6 literal", onecliTestToken, map[string]any{"url": "https://[::1]/"}, "DNS name"},
		{"unknown method", onecliTestToken, map[string]any{"url": good, "method": "TRACE"}, "method must be one of"},
		{"Authorization header", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"authorization": "Bearer mine"}}, "gateway adds the credential"},
		{"Cookie header", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"Cookie": "a=b"}}, "gateway adds the credential"},
		{"Host header", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"Host": "other.test"}}, "gateway adds the credential"},
		{"service id as a header", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"X-OneCLI-Service-Id": "svc_2"}}, "gateway adds the credential"},
		{"header value with a line break", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"X-Test": "a\r\nb"}}, "control characters"},
		{"header name with a space", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"X Test": "a"}}, "not allowed"},
		{"nested header value", onecliTestToken, map[string]any{"url": good, "headers": map[string]any{"X-Test": map[string]any{"a": 1}}}, "text value"},
		{"headers that are not an object", onecliTestToken, map[string]any{"url": good, "headers": "not json"}, "must be a JSON object"},
		{"headers as a list", onecliTestToken, map[string]any{"url": good, "headers": []any{"a"}}, "must be a JSON object"},
		{"service id with a line break", onecliTestToken, map[string]any{"url": good, "service_id": "svc\n1"}, "not a service id"},
		{"oversized body", onecliTestToken, map[string]any{"url": good, "method": "POST", "body": strings.Repeat("x", onecliMaxRequestBytes+1)}, "body exceeds"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := newOnecliFake(t)
			env, raw := onecliRun(t, fake.tool(tc.token), tc.args)
			if !strings.Contains(env.Error, tc.want) {
				t.Errorf("_ERROR = %q, want it to contain %q", env.Error, tc.want)
			}
			if strings.Contains(raw, onecliTestToken) {
				t.Errorf("result contains the session token: %s", raw)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if len(fake.auth) != 0 {
				t.Errorf("%d requests were sent, want none", len(fake.auth))
			}
		})
	}
}

func TestOneCLI_UnparseableArgumentsAreAnEnvelope(t *testing.T) {
	fake := newOnecliFake(t)
	raw, err := fake.tool(onecliTestToken).InvokableRun(context.Background(), `{"url": 5`)
	if err != nil || !strings.Contains(raw, "parse arguments") {
		t.Errorf("raw = %s, err = %v", raw, err)
	}
}

func TestOneCLI_HostWithNoServiceIsAGatewayRefusal(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://api.other.test/v1/things"})
	if env.Status != http.StatusForbidden || !strings.Contains(env.Body, `"no_service"`) {
		t.Errorf("status = %d, body = %q, want 403 and the gateway's answer", env.Status, env.Body)
	}
	for _, want := range []string{"the gateway refused the call (no_service)", "https://app.onecli.test/v/vault_1?add=api.other.test"} {
		if !strings.Contains(env.Error, want) {
			t.Errorf("_ERROR = %q, want it to contain %q", env.Error, want)
		}
	}
	if len(fake.calls()) != 0 {
		t.Errorf("the API was reached for a host with no service")
	}
}

func TestOneCLI_SeveralServicesListsTheChoices(t *testing.T) {
	fake := newOnecliFake(t)
	env, raw := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://two-accounts.test/v1/me"})
	if env.Status != http.StatusConflict || !strings.Contains(env.Error, "service_id set to the id of one of the services listed in body") {
		t.Errorf("status = %d, _ERROR = %q", env.Status, env.Error)
	}
	for _, id := range []string{"conn_1", "conn_2"} {
		if !strings.Contains(env.Body, id) {
			t.Errorf("body = %q, want the choice %q", env.Body, id)
		}
	}
	if strings.Contains(raw, onecliTestToken) {
		t.Errorf("result leaks the token: %s", raw)
	}
}

func TestOneCLI_APIErrorThatLooksLikeARefusalKeepsItsBody(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/rate-limited"})
	if env.Status != http.StatusTooManyRequests || !strings.Contains(env.Body, `"retry_after":30`) {
		t.Errorf("status = %d, body = %q, want 429 and the API's whole answer", env.Status, env.Body)
	}
}

func TestOneCLI_TheAPIsOwnErrorIsAnAnswer(t *testing.T) {
	fake := newOnecliFake(t)
	for path, status := range map[string]int{"/upstream-error": http.StatusInternalServerError, "/shares-a-code-name": http.StatusTooManyRequests} {
		env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + path})
		if env.Error != "" || env.Status != status || env.Body == "" {
			t.Errorf("%s: status = %d, _ERROR = %q, body = %q", path, env.Status, env.Error, env.Body)
		}
	}
	if got := len(fake.calls()); got != 2 {
		t.Errorf("the API was called %d times, want 2: nothing is retried", got)
	}
}

func TestOneCLI_SessionThatNoLongerWorksSaysWhy(t *testing.T) {
	tests := map[string]string{
		"session_paused":  "is paused",
		"session_over":    "has ended or expired",
		"unauthenticated": "did not accept the session token",
	}
	for code, want := range tests {
		t.Run(code, func(t *testing.T) {
			fake := newOnecliFake(t)
			fake.setSession(code)
			env, raw := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/v1/items"})
			if !strings.Contains(env.Error, want) {
				t.Errorf("_ERROR = %q, want it to contain %q", env.Error, want)
			}
			if strings.Contains(raw, onecliTestToken) || strings.Contains(raw, "Invalid API key") {
				t.Errorf("result echoes the token or the API's text: %s", raw)
			}
			if len(fake.calls()) != 0 {
				t.Errorf("the gateway was called for a session that does not work")
			}
		})
	}
}

func TestOneCLI_SessionPausedAtTheGateway(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/session-paused"})
	if !strings.Contains(env.Error, "is paused") {
		t.Errorf("_ERROR = %q", env.Error)
	}
}

func TestOneCLI_TokenReflectedByTheAPIIsRemoved(t *testing.T) {
	fake := newOnecliFake(t)
	env, raw := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/reflects-session-token"})
	if env.Status != http.StatusOK || !strings.Contains(env.Body, onecliRedacted) {
		t.Errorf("status = %d, body = %q", env.Status, env.Body)
	}
	if strings.Contains(raw, onecliTestToken) {
		t.Errorf("result contains the session token: %s", raw)
	}
}

func TestOneCLI_RedirectIsNotFollowed(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/redirect"})
	if env.Status != http.StatusFound || env.Location != "https://"+onecliTestHost+"/followed" {
		t.Errorf("status = %d, location = %q, want 302 and the new address", env.Status, env.Location)
	}
	for _, call := range fake.calls() {
		if call.Path == "/followed" {
			t.Errorf("the redirect was followed")
		}
	}
}

func TestOneCLI_LargeAnswerIsCut(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/big"})
	if !env.Truncated || len(env.Body) != onecliMaxResponseBytes {
		t.Errorf("truncated = %v, len(body) = %d", env.Truncated, len(env.Body))
	}
}

func TestOneCLI_BinaryAnswerIsDescribed(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"url": "https://" + onecliTestHost + "/binary"})
	if env.Body != "[300 bytes of application/octet-stream not shown]" {
		t.Errorf("body = %q", env.Body)
	}
}

func TestOneCLI_HeadHasNoBody(t *testing.T) {
	fake := newOnecliFake(t)
	env, _ := onecliRun(t, fake.tool(onecliTestToken), map[string]any{"method": "HEAD", "url": "https://" + onecliTestHost + "/v1/items"})
	if env.Error != "" || env.Status != http.StatusOK || env.Body != "" {
		t.Errorf("status = %d, body = %q, _ERROR = %q", env.Status, env.Body, env.Error)
	}
}

func TestOneCLI_SlowAPITimesOut(t *testing.T) {
	fake := newOnecliFake(t)
	tool := fake.tool(onecliTestToken)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	raw, err := tool.InvokableRun(ctx, `{"url": "https://`+onecliTestHost+`/slow"}`)
	if err != nil {
		t.Fatalf("InvokableRun returned a Go error: %v", err)
	}
	if !strings.Contains(raw, "gave no answer in time") || strings.Contains(raw, "127.0.0.1") {
		t.Errorf("raw = %s", raw)
	}
}

func TestOneCLI_UnreachableAPIDoesNotLeakTheAddressOrToken(t *testing.T) {
	tool := newOneCLITool(nil, onecliTestToken, "http://127.0.0.1:1", onecliLoopback)
	env, raw := onecliRun(t, tool, map[string]any{"url": "https://" + onecliTestHost + "/v1/items"})
	if !strings.Contains(env.Error, "could not reach the OneCLI API") {
		t.Errorf("_ERROR = %q", env.Error)
	}
	if strings.Contains(raw, "127.0.0.1") || strings.Contains(raw, onecliTestToken) {
		t.Errorf("result leaks the address or the token: %s", raw)
	}
}

func TestOneCLI_PrivateAPIAddressIsBlockedByTheSSRFGuard(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "")
	tool := NewOneCLITool(onecliTestToken, "http://127.0.0.1:1")
	env, _ := onecliRun(t, tool, map[string]any{"url": "https://" + onecliTestHost + "/v1/items"})
	if !strings.Contains(env.Error, "private address") {
		t.Errorf("_ERROR = %q, want the SSRF refusal", env.Error)
	}
}

func TestOneCLI_PlainHTTPToAPublicAddressIsRefused(t *testing.T) {
	publicIP := net.ParseIP("93.184.216.34")

	t.Run("the OneCLI API", func(t *testing.T) {
		fake := newOnecliFake(t)
		resolve := func(string) (string, net.IP, error) { return "onecli.example", publicIP, nil }
		tool := newOneCLITool(nil, onecliTestToken, "http://onecli.example", resolve)
		env, raw := onecliRun(t, tool, map[string]any{"url": "https://" + onecliTestHost + "/v1/items"})
		if !strings.Contains(env.Error, "the OneCLI API is at a public address without https") {
			t.Errorf("_ERROR = %q, want the cleartext refusal", env.Error)
		}
		if strings.Contains(raw, onecliTestToken) || strings.Contains(raw, "onecli.example") {
			t.Errorf("result leaks the token or the address: %s", raw)
		}
		if len(fake.auth) != 0 {
			t.Errorf("the token was sent %d time(s), want 0", len(fake.auth))
		}
	})

	t.Run("the gateway named by the API", func(t *testing.T) {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"gateway":{"address":"gw.example:80","scheme":"http"}}`))
		}))
		defer api.Close()
		resolve := func(rawURL string) (string, net.IP, error) {
			u, err := url.Parse(rawURL)
			if err != nil {
				return "", nil, err
			}
			if u.Hostname() == "gw.example" {
				return u.Hostname(), publicIP, nil
			}
			return u.Hostname(), net.ParseIP("127.0.0.1"), nil
		}
		tool := newOneCLITool(nil, onecliTestToken, api.URL, resolve)
		env, raw := onecliRun(t, tool, map[string]any{"url": "https://" + onecliTestHost + "/v1/items"})
		if !strings.Contains(env.Error, "the OneCLI gateway is at a public address without https") {
			t.Errorf("_ERROR = %q, want the cleartext refusal", env.Error)
		}
		if strings.Contains(raw, onecliTestToken) || strings.Contains(raw, "gw.example") {
			t.Errorf("result leaks the token or the address: %s", raw)
		}
	})
}

func TestOneCLI_GatewayAddressFromTheAPIIsChecked(t *testing.T) {
	for _, address := range []string{"", "evil.test/path:80", "user@evil.test:80", "evil.test"} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"gateway": map[string]any{"address": address, "scheme": "https"}})
		}))
		tool := newOneCLITool(nil, onecliTestToken, api.URL, onecliLoopback)
		env, _ := onecliRun(t, tool, map[string]any{"url": "https://" + onecliTestHost + "/"})
		api.Close()
		if !strings.Contains(env.Error, "named no gateway") {
			t.Errorf("address %q: _ERROR = %q", address, env.Error)
		}
	}
}

func TestOneCLI_DefaultsToOneCLICloud(t *testing.T) {
	for _, apiURL := range []string{"", "  ", "https://api.onecli.sh/"} {
		if got := NewOneCLITool(onecliTestToken, apiURL).apiURL; got != OneCLIDefaultAPIURL {
			t.Errorf("apiURL for %q = %q", apiURL, got)
		}
	}
}

func TestBuildByName_OneCLIReadsCanvasParams(t *testing.T) {
	tools, err := BuildAll([]string{"OneCLIRequest"}, map[string]map[string]any{
		"oneclirequest": {"api_key": " " + onecliTestToken + " ", "api_url": "https://onecli.example.test/"},
	})
	if err != nil {
		t.Fatalf("BuildAll: %v", err)
	}
	built, ok := tools[0].(*OneCLITool)
	if !ok {
		t.Fatalf("tools[0] = %T, want *OneCLITool", tools[0])
	}
	if built.token != onecliTestToken || built.apiURL != "https://onecli.example.test" {
		t.Errorf("token = %q, apiURL = %q", built.token, built.apiURL)
	}
}

func TestBuildByName_OneCLIRejectsInvalidParams(t *testing.T) {
	for _, params := range []map[string]any{
		{"api_key": 5},
		{"api_url": 5},
		{"api_url": "onecli.example.test"},
		{"api_url": "ftp://onecli.example.test"},
		{"api_url": "https://user:pw@onecli.example.test"},
		{"api_url": "https://onecli.example.test/?a=b"},
	} {
		if _, err := BuildByName("onecli", params); err == nil {
			t.Errorf("BuildByName(onecli, %v) succeeded, want an error", params)
		}
	}
}
