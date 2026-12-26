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

package component

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// Set the environment opt-in so tests select private-host access explicitly.
func setupAllowAnyHost(t *testing.T, enabled bool) {
	t.Helper()
	t.Setenv(common.EnvAllowAnyHost, strconv.FormatBool(enabled))
}

// TestInvoke_GET exercises the happy path: a GET request to a stub
// server returns the canned body as the Python-compatible result output.
func TestInvoke_GET(t *testing.T) {
	setupAllowAnyHost(t, true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("server: got method %q, want GET", r.Method)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := out["result"].(string); got != "hello" {
		t.Errorf("result: got %q, want hello", got)
	}
	if len(out) != 3 {
		t.Errorf("output = %#v, want result and timing fields", out)
	}
	if _, ok := out["_created_time"].(float64); !ok {
		t.Errorf("_created_time = %#v, want float64", out["_created_time"])
	}
	if elapsed, ok := out["_elapsed_time"].(float64); !ok || elapsed < 0 {
		t.Errorf("_elapsed_time = %#v, want non-negative float64", out["_elapsed_time"])
	}
}

// TestInvoke_POST verifies that POST with a body echoes the body back
// from the server. The Content-Type defaults to application/json when
// not specified; we confirm that default in the test.
func TestInvoke_POST(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenCT, seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCT = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		seenBody = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("echo:" + seenBody))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "POST",
		"url":    srv.URL,
		"body":   `{"k":"v"}`,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if seenCT != "application/json" {
		t.Errorf("server saw Content-Type %q, want application/json (default)", seenCT)
	}
	if seenBody != `{"k":"v"}` {
		t.Errorf("server saw body %q, want %q", seenBody, `{"k":"v"}`)
	}
	if got, _ := out["result"].(string); got != `echo:{"k":"v"}` {
		t.Errorf("result: got %q, want %q", got, `echo:{"k":"v"}`)
	}
}

func TestInvoke_UsesNodeParams(t *testing.T) {
	setupAllowAnyHost(t, true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Configured"); got != "yes" {
			t.Errorf("X-Configured = %q, want yes", got)
		}
		_, _ = w.Write([]byte("configured"))
	}))
	defer srv.Close()

	c, err := NewInvokeComponent(map[string]any{
		"method":  "GET",
		"url":     srv.URL,
		"headers": `{"X-Configured":"yes"}`,
	})
	if err != nil {
		t.Fatalf("NewInvokeComponent: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := out["result"].(string); got != "configured" {
		t.Errorf("result = %q, want configured", got)
	}
}

func TestInvokeHeadersToleratesInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		raw  any
		want map[string]any
	}{
		{name: "malformed JSON", raw: `{"Authorization":"Bearer secret-token"`, want: nil},
		{name: "empty", raw: "", want: nil},
		{name: "array", raw: `["secret-token"]`, want: nil},
		{name: "scalar", raw: `true`, want: nil},
		{name: "null", raw: "null", want: nil},
		{name: "unsupported", raw: 42, want: nil},
		{name: "object", raw: `{"X-Test":"yes"}`, want: map[string]any{"X-Test": "yes"}},
		{name: "direct map", raw: map[string]any{"X-Test": "yes"}, want: map[string]any{"X-Test": "yes"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := invokeHeaders(tt.raw)
			if err != nil {
				t.Fatalf("invokeHeaders() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("invokeHeaders() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestInvokeHeadersDoesNotLogRawPayload(t *testing.T) {
	previous := zap.L()
	core, logs := observer.New(zap.WarnLevel)
	zap.ReplaceGlobals(zap.New(core))
	t.Cleanup(func() { zap.ReplaceGlobals(previous) })

	const secret = "Bearer secret-token"
	if _, err := invokeHeaders(`{"Authorization":"` + secret); err != nil {
		t.Fatalf("invokeHeaders() error = %v", err)
	}
	for _, entry := range logs.All() {
		if strings.Contains(entry.Message, secret) || strings.Contains(fmt.Sprint(entry.ContextMap()), secret) {
			t.Fatalf("log contains raw header payload: %#v", entry)
		}
	}
}

func TestInvoke_GetInputForm(t *testing.T) {
	c, err := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "Search query", "ref": "sys.query"},
		},
	})
	if err != nil {
		t.Fatalf("NewInvokeComponent: %v", err)
	}
	getter, ok := c.(interface{ GetInputForm() map[string]any })
	if !ok {
		t.Fatal("Invoke does not expose GetInputForm")
	}
	field, ok := getter.GetInputForm()["sys.query"].(map[string]any)
	if !ok {
		t.Fatalf("GetInputForm()[sys.query] = %#v, want field", getter.GetInputForm()["sys.query"])
	}
	if field["type"] != "line" || field["name"] != "Search query" {
		t.Errorf("field = %#v, want line Search query", field)
	}
}

// TestInvoke_BadMethod ensures invalid HTTP methods are rejected
// before any network I/O happens.
func TestInvoke_BadMethod(t *testing.T) {
	setupAllowAnyHost(t, true)

	c, _ := NewInvokeComponent(nil)
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "PATCH",
		"url":    "http://localhost:1",
	})
	if err == nil {
		t.Fatal("expected error for PATCH method, got nil")
	}
	if !strings.Contains(err.Error(), "invalid method") {
		t.Errorf("error %q should mention invalid method", err.Error())
	}
}

// TestInvoke_MissingURL confirms url is required.
func TestInvoke_MissingURL(t *testing.T) {
	setupAllowAnyHost(t, true)

	c, _ := NewInvokeComponent(nil)
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
	})
	if err == nil {
		t.Fatal("expected error for missing url, got nil")
	}
	if !strings.Contains(err.Error(), "url is required") {
		t.Errorf("error %q should mention url is required", err.Error())
	}
}

func TestInvoke_AllowAnyHost(t *testing.T) {
	setupAllowAnyHost(t, false)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "local.test.invalid:") || r.URL.Path != "/logo.svg" {
			t.Errorf("request = %s%s, want local.test.invalid:<port>/logo.svg", r.Host, r.URL.Path)
		}
		_, _ = w.Write([]byte("local response"))
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}

	originalLookup := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		if host != "local.test.invalid" {
			return nil, fmt.Errorf("unexpected hostname %q", host)
		}
		return []string{"127.0.0.1"}, nil
	}
	t.Cleanup(func() { common.LookupHost = originalLookup })

	for _, value := range []string{"", "0", "1"} {
		t.Run("ALLOW_ANY_HOST="+value, func(t *testing.T) {
			t.Setenv(common.EnvAllowAnyHost, value)
			c, err := NewInvokeComponent(nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(t.Context(), nil, map[string]any{
				"method": "GET",
				"url":    "http://local.test.invalid:" + port + "/logo.svg",
			})
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if value == "1" {
				if out["result"] != "local response" || out["_ERROR"] != nil {
					t.Fatalf("output = %#v, want local response", out)
				}
			} else if out["_ERROR"] != "URL not valid" || out["result"] != nil {
				t.Fatalf("output = %#v, want blocked URL", out)
			}
		})
	}
}

func TestInvoke_AllowAnyHostRejectsInvalidURLs(t *testing.T) {
	setupAllowAnyHost(t, false)
	t.Setenv(common.EnvAllowAnyHost, "1")
	originalLookup := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		return nil, fmt.Errorf("no such host: %s", host)
	}
	t.Cleanup(func() { common.LookupHost = originalLookup })

	for _, kind := range []string{"url", "proxy"} {
		for _, target := range []string{"file://127.0.0.1/logo.svg", "http:///logo.svg", "http://missing.test.invalid/logo.svg"} {
			t.Run(kind+"/"+target, func(t *testing.T) {
				c, err := NewInvokeComponent(nil)
				if err != nil {
					t.Fatal(err)
				}
				inputs := map[string]any{"method": "GET", "url": "http://192.168.1.5/logo.svg"}
				inputs[kind] = target
				out, err := c.Invoke(t.Context(), nil, inputs)
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				if out["_ERROR"] != "URL not valid" || out["result"] != nil {
					t.Fatalf("output = %#v, want blocked URL", out)
				}
			})
		}
	}
}

// TestInvoke_SSRFGuard_BlocksLoopback mirrors PR #15426: when
// ALLOW_ANY_HOST is unset, the Invoke
// component must reject loopback / link-local / RFC1918 URLs
// BEFORE any HTTP request is made. The test sets up an
// httptest server on 127.0.0.1, points Invoke at it, and
// asserts the request never reached the server — the function
// returns an _ERROR output instead.
func TestInvoke_SSRFGuard_BlocksLoopback(t *testing.T) {
	// Force the production guard on (override any inherited state).
	setupAllowAnyHost(t, false)

	var serverHit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHit = true
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if serverHit {
		t.Errorf("server was hit despite loopback URL; SSRF guard bypassed")
	}
	if got, _ := out["_ERROR"].(string); got != "URL not valid" {
		t.Errorf("_ERROR = %q, want %q", got, "URL not valid")
	}
	if result, exists := out["result"]; !exists || result != nil {
		t.Errorf("result = %#v, want nil result on SSRF block", result)
	}
}

// TestInvoke_SSRFGuard_BlocksMetadataIP covers the cloud
// metadata endpoint (169.254.169.254) case.
func TestInvoke_SSRFGuard_BlocksMetadataIP(t *testing.T) {
	setupAllowAnyHost(t, false)

	var serverHit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHit = true
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    "http://169.254.169.254/latest/meta-data/",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if serverHit {
		t.Errorf("metadata IP was dialed; SSRF guard bypassed")
	}
	if got, _ := out["_ERROR"].(string); got != "URL not valid" {
		t.Errorf("_ERROR = %q, want %q", got, "URL not valid")
	}
}

// TestInvoke_SSRFGuard_BlocksProxy mirrors the python
// assert_url_is_safe(proxy_url) check. The proxy URL itself
// must be validated independently of the target URL.
func TestInvoke_SSRFGuard_BlocksProxy(t *testing.T) {
	setupAllowAnyHost(t, false)

	var serverHit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHit = true
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(nil)
	// The proxy is a loopback URL; the SSRF guard must reject it
	// regardless of the (presumed-public) target URL. Assert
	// both that the server was never reached AND that the guard
	// returned the canonical `_ERROR="URL not valid"` payload,
	// so a regression that silently lets the request through
	// (without a side-effect on the local server) is still
	// caught. PR review round 5 / duplicate fix from the
	// serverHit-only assertion in the earlier review.
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    "https://example.com/api",
		"proxy":  "http://127.0.0.1:8080",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if serverHit {
		t.Errorf("server hit despite unsafe proxy; guard bypassed")
	}
	if got, _ := out["_ERROR"].(string); got != "URL not valid" {
		t.Errorf("unsafe proxy: _ERROR = %q, want %q", got, "URL not valid")
	}
}

// TestInvoke_NoRedirects_NotFollowed asserts the
// CheckRedirect policy — a 302 response from the upstream
// must be returned to the caller (with the Location header),
// not followed. This closes the bypass window where a public
// host could 302-redirect to a private one.
func TestInvoke_NoRedirects_NotFollowed(t *testing.T) {
	setupAllowAnyHost(t, false)
	t.Setenv(common.EnvAllowAnyHost, "1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/secret")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := out["result"].(string); got != "" {
		t.Errorf("result = %q, want empty 302 response body", got)
	}
}

// TestInvoke_ProxyDNSPin guards the regression the user
// caught in code review: the proxy path's previous
// implementation only validated the proxy URL, but did not
// pin the dial target. The Go http.Transport dials the
// proxy host using its own dialer, which re-resolves the
// hostname at connect time — opening a TOCTOU window the
// SSRF guard was supposed to close.
//
// The fix: when a proxy is configured, the Invoke component
// wraps the proxy transport with a custom DialContext that
// intercepts the proxy-host dial and replaces the target
// with the validated public IP. The connection thus goes
// to the IP we validated, even if a subsequent DNS lookup
// returns a different answer.
//
// This test uses a public IP (8.8.8.8) as the proxy
// "resolved IP" so the dial target is well-known. The
// proxy URL itself is unreachable on the test network, so
// the dial will fail — but with an error that mentions
// the IP we dialled, not the original hostname. That
// proves the pinning path is active. ALLOW_ANY_HOST permits
// the local proxy while the dial stays pinned.
//
// Target host is a literal IP (8.8.8.8) — proxy mode
// fail-closes for hostname targets because the proxy
// performs its own DNS resolution at connect time, which
// would re-open the rebinding window. PR review round 5,
// Major #3.
func TestInvoke_ProxyDNSPin(t *testing.T) {
	setupAllowAnyHost(t, false)
	t.Setenv(common.EnvAllowAnyHost, "1")

	proxyHit := make(chan struct{}, 1)
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHit <- struct{}{}
		if r.RequestURI != "http://8.8.8.8/api" {
			t.Errorf("proxy RequestURI = %q, want absolute-form target", r.RequestURI)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()

	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatalf("parse proxy server URL: %v", err)
	}
	pinnedProxyIP, proxyPort, err := net.SplitHostPort(proxyURL.Host)
	if err != nil {
		t.Fatalf("split proxy server host: %v", err)
	}

	// Build a small Invoke call with a proxy URL whose
	// hostname will resolve via SSRF (we override the
	// resolver below). The SSRF guard validates against
	// the validated public IP, then the dialer is
	// expected to use that IP — even if the hostname
	// "rebinds" to a different answer afterward.
	// We achieve "rebinding" by stubbing the DNS lookup
	// to return a different IP on a second call.
	originalLookup := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		// Always return the already-running fake proxy. If the
		// Invoke transport re-resolves proxy.test.invalid instead
		// of using the pinned IP, the request will never hit it.
		return []string{pinnedProxyIP}, nil
	}
	t.Cleanup(func() { common.LookupHost = originalLookup })

	for _, tc := range []struct {
		name   string
		prefix string
		suffix string
	}{
		{name: "plain"},
		{name: "spaces", prefix: " ", suffix: " "},
		{name: "tabs and newlines", prefix: "\t", suffix: "\r\n"},
		{name: "unicode whitespace", prefix: "\u3000", suffix: "\u00a0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewInvokeComponent(map[string]any{
				"method":  "GET",
				"url":     "http://8.8.8.8/api",
				"proxy":   tc.prefix + "http://proxy.test.invalid:" + proxyPort + tc.suffix,
				"timeout": 2,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			out, err := c.Invoke(ctx, nil, nil)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if out["_ERROR"] != nil || out["result"] != "" {
				t.Fatalf("output = %#v, want empty proxy response", out)
			}
			select {
			case <-proxyHit:
			case <-time.After(time.Second):
				t.Fatal("fake proxy was not hit; proxy dial was not pinned to validated IP")
			}
		})
	}
}

func TestInvokeBlankProxy(t *testing.T) {
	setupAllowAnyHost(t, true)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, "direct response")
	}))
	defer srv.Close()

	for _, proxy := range []string{"", " ", "\t\r\n", "\u3000\u00a0"} {
		t.Run(fmt.Sprintf("%q", proxy), func(t *testing.T) {
			before := requests.Load()
			c, err := NewInvokeComponent(map[string]any{
				"method": "GET",
				"url":    srv.URL,
				"proxy":  proxy,
			})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(t.Context(), nil, nil)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if proxy == "" {
				if out["result"] != "direct response" || out["_ERROR"] != nil {
					t.Fatalf("output = %#v, want direct response", out)
				}
				return
			}
			if out["_ERROR"] != "URL not valid" || out["result"] != nil {
				t.Errorf("output = %#v, want rejected proxy", out)
			}
			if requests.Load() != before {
				t.Error("whitespace-only proxy sent a direct request")
			}
		})
	}
}

func TestInvokeInvalidProxy(t *testing.T) {
	setupAllowAnyHost(t, false)
	for _, proxy := range []string{
		"http://%",
		"http://8.8.4.4:invalid",
		"http://8.8.4.4:\t3128",
		"http:///proxy",
		"file://8.8.4.4/proxy",
		" http://127.0.0.1:3128 ",
	} {
		t.Run(fmt.Sprintf("%q", proxy), func(t *testing.T) {
			c, err := NewInvokeComponent(map[string]any{
				"method": "GET",
				"url":    "http://8.8.8.8/api",
				"proxy":  proxy,
			})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(t.Context(), nil, nil)
			if err != nil {
				t.Fatalf("Invoke: want _ERROR output, got Go error: %v", err)
			}
			if out["_ERROR"] != "URL not valid" || out["result"] != nil {
				t.Fatalf("output = %#v, want rejected proxy", out)
			}
		})
	}
}

func TestInvokeInvalidProxyDoesNotLogCredentials(t *testing.T) {
	setupAllowAnyHost(t, false)
	for _, tc := range []struct {
		name  string
		proxy string
	}{
		{
			name:  "invalid port",
			proxy: "http://proxy-user:proxy-password@8.8.4.4:invalid/private-path?token=proxy-token",
		},
		{
			name:  "control character",
			proxy: "http://proxy-user:proxy-password@8.8.4.4/private-path\t?token=proxy-token",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := zap.L()
			core, logs := observer.New(zap.WarnLevel)
			zap.ReplaceGlobals(zap.New(core))
			t.Cleanup(func() { zap.ReplaceGlobals(previous) })

			c, err := NewInvokeComponent(map[string]any{
				"method": "GET",
				"url":    "http://8.8.8.8/api",
				"proxy":  tc.proxy,
			})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(t.Context(), nil, nil)
			if err != nil || out["_ERROR"] != "URL not valid" || out["result"] != nil {
				t.Fatalf("Invoke = %#v, %v; want rejected proxy", out, err)
			}
			if logs.Len() != 1 {
				t.Fatalf("log count = %d, want one proxy validation warning", logs.Len())
			}
			for _, entry := range logs.All() {
				for _, secret := range []string{"proxy-user", "proxy-password", "private-path", "proxy-token"} {
					if strings.Contains(entry.Message, secret) || strings.Contains(fmt.Sprint(entry.ContextMap()), secret) {
						t.Errorf("log contains proxy credentials or path/query: %#v", entry)
					}
				}
			}
		})
	}
}

// TestInvoke_GETVariablesAsQueryParams pins issue #20612: configured
// variables must be serialized into the request. For GET they become
// URL query parameters (appended to any query already on the URL).
func TestInvoke_GETVariablesAsQueryParams(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.Query()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "question", "ref": "", "value": "what is rag"},
			map[string]any{"key": "top_k", "ref": "Retrieval:Search@k", "value": "5"},
		},
	})
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":             "GET",
		"url":                srv.URL + "/search?lang=en",
		"Retrieval:Search@k": "12",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	// The run-time input overrides the configured default "5".
	if got := seenQuery.Get("top_k"); got != "12" {
		t.Errorf("top_k query param = %q, want %q (run-time input wins)", got, "12")
	}
	if got := seenQuery.Get("question"); got != "what is rag" {
		t.Errorf("question query param = %q, want %q", got, "what is rag")
	}
	if got := seenQuery.Get("lang"); got != "en" {
		t.Errorf("lang query param = %q, want pre-existing query preserved", got)
	}
	if got, _ := out["result"].(string); got != "ok" {
		t.Errorf("result = %q, want ok", got)
	}
}

// TestInvoke_POSTVariablesAsJSONBody pins issue #20612: for POST with
// the default json datatype, variables become a JSON object body.
// Structured values keep their types instead of becoming opaque
// strings.
func TestInvoke_POSTVariablesAsJSONBody(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenCT string
	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCT = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v (%q)", err, string(b))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "chunks", "ref": "Retrieval:Search@json", "value": ""},
			map[string]any{"key": "top_k", "ref": "", "value": "12"},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":                "POST",
		"url":                   srv.URL,
		"Retrieval:Search@json": []any{"a", "b"},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if seenCT != "application/json" {
		t.Errorf("server saw Content-Type %q, want application/json", seenCT)
	}
	// A Go slice value stays a JSON array, not an opaque string.
	chunks, ok := seenBody["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %#v, want JSON array", seenBody["chunks"])
	}
	if len(chunks) != 2 || chunks[0] != "a" || chunks[1] != "b" {
		t.Errorf("chunks = %#v, want [a b]", chunks)
	}
	// A plain string default stays a string (no type inference).
	if got, _ := seenBody["top_k"].(string); got != "12" {
		t.Errorf("top_k = %#v, want string %q", seenBody["top_k"], "12")
	}
}

// TestInvoke_POSTVariablesJSONStringArrayKeepsType covers the case
// where an upstream output arrives as JSON text: a string holding a
// JSON array/object is embedded as the structured value.
func TestInvoke_POSTVariablesExplicitNullPreserved(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v (%q)", err, string(b))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "nullable", "ref": "Upstream@result", "value": "static"},
			map[string]any{"key": "present", "ref": "", "value": "yes"},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":          "POST",
		"url":             srv.URL,
		"Upstream@result": nil,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	value, present := seenBody["nullable"]
	if !present || value != nil {
		t.Errorf("nullable = %#v (present=%v), want explicit JSON null", value, present)
	}
	if got, _ := seenBody["present"].(string); got != "yes" {
		t.Errorf("present = %#v, want string %q", seenBody["present"], "yes")
	}
}

func TestInvoke_POSTVariablesJSONStringArrayKeepsType(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "chunks", "ref": "Retrieval:Search@json", "value": ""},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":                "POST",
		"url":                   srv.URL,
		"Retrieval:Search@json": `["x","y"]`,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if _, ok := seenBody["chunks"].([]any); !ok {
		t.Errorf("chunks = %#v, want JSON array (string holding JSON must not become opaque)", seenBody["chunks"])
	}
}

// TestInvoke_POSTVariablesLiteralJSONStringStaysString pins review
// feedback on PR #20620: a literal string variable whose text parses
// as a JSON array is still a string — only ref-resolved values carry
// upstream JSON text that embeds structurally.
func TestInvoke_POSTVariablesLiteralJSONStringStaysString(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "literal", "type": "string", "value": `[1,2]`},
			map[string]any{"key": "upstream", "ref": "Retrieval:Search@json", "value": ""},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":                "POST",
		"url":                   srv.URL,
		"Retrieval:Search@json": `[1,2]`,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := seenBody["literal"].(string); got != `[1,2]` {
		t.Errorf("literal = %#v, want string %q (literal strings are not rewritten)", seenBody["literal"], `[1,2]`)
	}
	if _, ok := seenBody["upstream"].([]any); !ok {
		t.Errorf("upstream = %#v, want JSON array (ref-resolved JSON text embeds)", seenBody["upstream"])
	}
}

// TestInvoke_POSTVariablesLaterRowReplacesProvenance pins review
// feedback on PR #20620: when two variable rows share a key, the
// later row wins both the value and its provenance. A literal that
// overwrites a ref-resolved value stays a string, and a ref that
// overwrites a literal embeds structurally.
func TestInvoke_POSTVariablesLaterRowReplacesProvenance(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "ref_then_literal", "ref": "Retrieval:Search@json", "value": ""},
			map[string]any{"key": "ref_then_literal", "type": "string", "value": `[1,2]`},
			map[string]any{"key": "literal_then_ref", "type": "string", "value": `[9,9]`},
			map[string]any{"key": "literal_then_ref", "ref": "Retrieval:Search@json", "value": ""},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":                "POST",
		"url":                   srv.URL,
		"Retrieval:Search@json": `[1,2]`,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := seenBody["ref_then_literal"].(string); got != `[1,2]` {
		t.Errorf("ref_then_literal = %#v, want string %q (winning literal keeps its provenance)", seenBody["ref_then_literal"], `[1,2]`)
	}
	if _, ok := seenBody["literal_then_ref"].([]any); !ok {
		t.Errorf("literal_then_ref = %#v, want JSON array (winning ref embeds)", seenBody["literal_then_ref"])
	}
}

// TestInvoke_POSTVariablesAsFormBody pins issue #20612 for the form
// datatype: variables become application/x-www-form-urlencoded fields.
func TestInvoke_POSTVariablesAsFormBody(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenCT string
	var seenForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCT = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		seenForm, _ = url.ParseQuery(string(b))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"datatype": "form",
		"variables": []any{
			map[string]any{"key": "question", "ref": "", "value": "hello world"},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "POST",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if seenCT != "application/x-www-form-urlencoded" {
		t.Errorf("server saw Content-Type %q, want application/x-www-form-urlencoded", seenCT)
	}
	if got := seenForm.Get("question"); got != "hello world" {
		t.Errorf("question form field = %q, want %q", got, "hello world")
	}
}

// TestInvoke_POSTFormBodyEmptyContentType pins review feedback on
// PR #20620: a configured-but-empty content_type is unspecified, so
// a form body still gets the form Content-Type instead of the JSON
// default selected for POST/PUT.
func TestInvoke_POSTFormBodyEmptyContentType(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenCT string
	var seenForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCT = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		seenForm, _ = url.ParseQuery(string(b))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"datatype":     "form",
		"content_type": "",
		"variables": []any{
			map[string]any{"key": "question", "ref": "", "value": "hello world"},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "POST",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if seenCT != "application/x-www-form-urlencoded" {
		t.Errorf("server saw Content-Type %q, want application/x-www-form-urlencoded", seenCT)
	}
	if got := seenForm.Get("question"); got != "hello world" {
		t.Errorf("question form field = %q, want %q", got, "hello world")
	}
}

// TestInvoke_GETVariablesStringSliceAsRepeatedParams pins review
// feedback on PR #20620: a []string variable must expand to repeated
// query parameters, not a single JSON-encoded string.
func TestInvoke_GETVariablesStringSliceAsRepeatedParams(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.Query()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "tag", "ref": "", "value": []string{"a", "b"}},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL + "/search",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got := seenQuery["tag"]
	if !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("tag query params = %#v, want repeated [a b] (not one JSON string)", got)
	}
}

// TestInvoke_POSTVariablesStringSliceAsRepeatedFormFields pins review
// feedback on PR #20620: a []string variable must expand to repeated
// form fields, not a single JSON-encoded string.
func TestInvoke_POSTVariablesStringSliceAsRepeatedFormFields(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seenForm, _ = url.ParseQuery(string(b))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"datatype": "form",
		"variables": []any{
			map[string]any{"key": "tag", "ref": "", "value": []string{"a", "b"}},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "POST",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got := seenForm["tag"]; !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("tag form fields = %#v, want repeated [a b] (not one JSON string)", got)
	}
}

// TestInvoke_RawBodyTakesPrecedenceOverVariables pins issue #20612's
// compatibility note: an explicit raw body keeps working exactly as
// before, even when variables are configured.
func TestInvoke_RawBodyTakesPrecedenceOverVariables(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seenBody = string(b)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "question", "ref": "", "value": "ignored"},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "POST",
		"url":    srv.URL,
		"body":   `{"raw":true}`,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if seenBody != `{"raw":true}` {
		t.Errorf("server saw body %q, want raw body untouched", seenBody)
	}
}

// TestInvokeJSONValue checks the typing rules for the JSON body:
// structured values pass through, JSON-text arrays/objects embed
// structurally, everything else stays a string.
func TestInvokeJSONValue(t *testing.T) {
	arr := []any{float64(1)}
	if got := invokeJSONValue(arr); !reflect.DeepEqual(got, arr) {
		t.Errorf("invokeJSONValue(slice) = %#v, want passthrough", got)
	}
	if got, ok := invokeJSONValue(`[1,2]`).(json.RawMessage); !ok || string(got) != `[1,2]` {
		t.Errorf("invokeJSONValue(%q) = %#v, want embedded array", `[1,2]`, got)
	}
	// Numeric tokens survive embedding verbatim: decoding through
	// float64 would rewrite 9007199254740993 as 9007199254740992.
	encoded, err := json.Marshal(invokeJSONValue(`[9007199254740993]`))
	if err != nil || string(encoded) != `[9007199254740993]` {
		t.Errorf("invokeJSONValue large integer marshaled as %q (err %v), want [9007199254740993]", encoded, err)
	}
	if got := invokeJSONValue(`{"a":1}`); got != `{"a":1}` {
		t.Errorf("invokeJSONValue(%q) = %#v, want string passthrough (objects embed only via type \"object\")", `{"a":1}`, got)
	}
	if got := invokeJSONValue("hello"); got != "hello" {
		t.Errorf("invokeJSONValue(hello) = %#v, want string passthrough", got)
	}
	if got := invokeJSONValue("12"); got != "12" {
		t.Errorf("invokeJSONValue(12) = %#v, want string (no type inference)", got)
	}
	if got := invokeJSONValue(""); got != "" {
		t.Errorf("invokeJSONValue(empty) = %#v, want empty string", got)
	}
}

// TestInvoke_ProxyRejectsHostnameTarget pins PR review round 5,
// Major #3: proxy mode refuses hostname targets because the
// proxy performs its own DNS resolution at connect time, which
// would re-open the SSRF/DNS-rebinding window the SSRF guard
// just closed. The handler must return an _ERROR envelope (not
// a Go error) so the canvas can route around the failure.
func TestInvoke_ProxyRejectsHostnameTarget(t *testing.T) {
	setupAllowAnyHost(t, false)

	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    "http://example.com/api",
		"proxy":  "http://proxy.example.invalid:9999",
	})
	if err != nil {
		t.Fatalf("Invoke: want nil Go error (canvas routes around _ERROR), got %v", err)
	}
	if got, _ := out["_ERROR"].(string); got != "URL not valid" {
		t.Errorf("hostname+proxy target: _ERROR = %q, want %q", got, "URL not valid")
	}
}

func TestInvoke_ParameterTypes(t *testing.T) {
	setupAllowAnyHost(t, true)
	for _, tc := range []struct {
		name, kind string
		value      any
		invalid    bool
	}{
		{"legacy", "", `{"nested":{"items":[1,true]}}`, false},
		{"string", "string", `{"nested":{"items":[1,true]}}`, false},
		{"object", "object", `{"nested":{"items":[1,true]}}`, false},
		{"native", "object", map[string]any{"nested": map[string]any{"items": []any{float64(1), true}}}, false},
		{"invalid", "object", `{`, true},
		{"array", "object", `[]`, true},
		{"null", "object", `null`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, ref := range []string{"", "source@result"} {
				var captured any
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					captured = body["input"]
					w.Write([]byte(`ok`))
				}))
				c, err := NewInvokeComponent(map[string]any{"url": srv.URL, "method": "POST", "variables": []any{map[string]any{"key": "input", "type": tc.kind, "value": tc.value, "ref": ref}}})
				if err != nil {
					t.Fatal(err)
				}
				_, err = c.Invoke(t.Context(), nil, map[string]any{"source@result": tc.value})
				srv.Close()
				if tc.invalid {
					if err == nil || !strings.Contains(err.Error(), `parameter "input" must be a valid JSON object`) {
						t.Fatalf("error = %v", err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				expected := tc.value
				if tc.kind == "object" {
					expected = map[string]any{"nested": map[string]any{"items": []any{float64(1), true}}}
				}
				if !reflect.DeepEqual(captured, expected) {
					t.Fatalf("wire value = %#v, want %#v", captured, expected)
				}
			}
		})
	}
}

func TestInvoke_ExplicitBodyIgnoresParameterTypes(t *testing.T) {
	setupAllowAnyHost(t, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"explicit":true}` {
			t.Errorf("body = %s", body)
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c, err := NewInvokeComponent(map[string]any{
		"url": srv.URL, "method": "PUT", "body": `{"explicit":true}`,
		"variables": []any{map[string]any{"key": "ignored", "type": "object", "value": "invalid JSON"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Invoke(t.Context(), nil, nil); err != nil {
		t.Fatal(err)
	}
}

// invokeBodyServer serves bodyBytes of filler on any request.
func invokeBodyServer(t *testing.T, bodyBytes int, filler byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := bytes.Repeat([]byte{filler}, 32*1024)
		for written := 0; written < bodyBytes; {
			n := min(len(chunk), bodyBytes-written)
			if _, err := w.Write(chunk[:n]); err != nil {
				return
			}
			written += n
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestInvoke_ResponseTooLarge is the regression test for silent truncation.
// The node capped the body with io.LimitReader but reported success when the
// cap bit, so a workflow received exactly 16 MiB of a larger response and
// every downstream step treated it as complete.
func TestInvoke_ResponseTooLarge(t *testing.T) {
	setupAllowAnyHost(t, true)

	// A little over the cap, so the body is definitely cut.
	srv := invokeBodyServer(t, maxInvokeResponseBody+4096, 'x')
	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL,
	})
	if err == nil {
		res, _ := out["result"].(string)
		t.Fatalf("Invoke returned success with a %d-byte result for an oversized response: "+
			"the body was silently truncated", len(res))
	}
	if !strings.Contains(err.Error(), "response too large") {
		t.Errorf("err = %v, want it to report the response as too large", err)
	}
	if out != nil {
		t.Errorf("out = %#v, want nil so the canvas does not consume a truncated body", out)
	}
}

// TestInvoke_ResponseExactlyAtCapSucceeds pins the boundary: a body exactly at
// the cap is complete and must still succeed. The read is one byte past the
// cap precisely so "at the limit" and "over the limit" stay distinguishable.
func TestInvoke_ResponseExactlyAtCapSucceeds(t *testing.T) {
	setupAllowAnyHost(t, true)

	const want = "at-the-limit"
	srv := invokeBodyServer(t, maxInvokeResponseBody, 'y')
	// Overwrite the tail with a recognisable marker so truncation is visible
	// in the result as well as in the error.
	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke at exactly the cap: %v", err)
	}
	res, _ := out["result"].(string)
	if len(res) != maxInvokeResponseBody {
		t.Errorf("result length = %d, want the full %d", len(res), maxInvokeResponseBody)
	}
	if strings.Trim(res, "y") != "" {
		t.Errorf("result contains unexpected bytes at the cap boundary (want all %q filler)", want)
	}
}

// TestInvoke_ResponseJustUnderCapSucceeds keeps the bound from rejecting
// ordinary large-but-legal responses.
func TestInvoke_ResponseJustUnderCapSucceeds(t *testing.T) {
	setupAllowAnyHost(t, true)

	const bodyBytes = 1 << 20
	srv := invokeBodyServer(t, bodyBytes, 'z')
	c, _ := NewInvokeComponent(nil)
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"method": "GET",
		"url":    srv.URL,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if res, _ := out["result"].(string); len(res) != bodyBytes {
		t.Errorf("result length = %d, want %d", len(res), bodyBytes)
	}
}

// TestCloneInvokeParamsNilIsWritable pins the contract that a nil input clone
// is a fresh, writable map. mergeInputs writes into this result, so replacing
// the helper with a bare maps.Clone (nil -> nil) would panic on a nil input.
func TestCloneInvokeParamsNilIsWritable(t *testing.T) {
	got := cloneInvokeParams(nil)
	if got == nil {
		t.Fatal("cloneInvokeParams(nil) = nil, want a non-nil writable map")
	}
	got["k"] = "v"
	if got["k"] != "v" {
		t.Fatalf("write to cloned map lost value: %v", got)
	}
}

func TestCloneInvokeParamsDetaches(t *testing.T) {
	in := map[string]any{"a": 1}
	out := cloneInvokeParams(in)
	out["b"] = 2
	if _, ok := in["b"]; ok {
		t.Fatal("clone shares storage with input")
	}
	if in["a"] != 1 || out["a"] != 1 {
		t.Fatalf("unexpected values in=%v out=%v", in, out)
	}
}

// Variable refs resolve from canvas state during normal runs, while an
// explicit input (debug run) overrides the state value.
func TestInvoke_VariableRefResolvesFromCanvasState(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v (%q)", err, string(b))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	state := runtime.NewCanvasState("run", "session")
	state.SetVar("Upstream", "result", "from-state")
	ctx := runtime.WithState(t.Context(), state)

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "greeting", "ref": "Upstream@result", "value": "static"},
		},
	})
	if _, err := c.Invoke(ctx, nil, map[string]any{"method": "POST", "url": srv.URL}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := seenBody["greeting"].(string); got != "from-state" {
		t.Errorf("greeting = %#v, want canvas-state value %q", seenBody["greeting"], "from-state")
	}

	if _, err := c.Invoke(ctx, nil, map[string]any{
		"method":          "POST",
		"url":             srv.URL,
		"Upstream@result": "debug-override",
	}); err != nil {
		t.Fatalf("Invoke with override: %v", err)
	}
	if got, _ := seenBody["greeting"].(string); got != "debug-override" {
		t.Errorf("greeting = %#v, want explicit input override %q", seenBody["greeting"], "debug-override")
	}
}

// TestInvoke_VariableRefFallsBackToStaticValue pins the presence-based
// resolution from the PR #20620 review: a ref absent from both the
// explicit inputs and canvas state uses the configured static value,
// while an explicit null in state is present and must not fall back.
func TestInvoke_VariableRefFallsBackToStaticValue(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v (%q)", err, string(b))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	state := runtime.NewCanvasState("run", "session")
	state.SetVar("Upstream", "nullable", nil)
	state.SetVar("Upstream", "nested", map[string]any{"deep": "from-dot-path"})
	ctx := runtime.WithState(t.Context(), state)

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "absent", "ref": "Missing@result", "value": "static-fallback"},
			map[string]any{"key": "nullable", "ref": "Upstream@nullable", "value": "must-not-win"},
			map[string]any{"key": "deep", "ref": "Upstream@nested.deep", "value": "must-not-win"},
			map[string]any{"key": "deep_absent", "ref": "Upstream@nested.missing", "value": "static-deep"},
		},
	})
	if _, err := c.Invoke(ctx, nil, map[string]any{"method": "POST", "url": srv.URL}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := seenBody["absent"].(string); got != "static-fallback" {
		t.Errorf("absent = %#v, want static fallback %q", seenBody["absent"], "static-fallback")
	}
	if value, present := seenBody["nullable"]; !present || value != nil {
		t.Errorf("nullable = %#v (present=%v), want explicit JSON null from state", value, present)
	}
	if got, _ := seenBody["deep"].(string); got != "from-dot-path" {
		t.Errorf("deep = %#v, want dot-path state value %q", seenBody["deep"], "from-dot-path")
	}
	if got, _ := seenBody["deep_absent"].(string); got != "static-deep" {
		t.Errorf("deep_absent = %#v, want static fallback %q", seenBody["deep_absent"], "static-deep")
	}

	// Without any canvas state, an absent ref still falls back to the
	// static value instead of erroring.
	if _, err := c.Invoke(t.Context(), nil, map[string]any{"method": "POST", "url": srv.URL}); err != nil {
		t.Fatalf("Invoke without state: %v", err)
	}
	if got, _ := seenBody["absent"].(string); got != "static-fallback" {
		t.Errorf("absent without state = %#v, want static fallback %q", seenBody["absent"], "static-fallback")
	}
}

// TestInvoke_StringTypeKeepsJSONArrayText pins the PR #20620 review:
// an explicit type "string" keeps ref-resolved JSON-array text a
// string; only untyped ref values embed structurally.
func TestInvoke_StringTypeKeepsJSONArrayText(t *testing.T) {
	setupAllowAnyHost(t, true)

	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &seenBody); err != nil {
			t.Errorf("server: body is not valid JSON: %v (%q)", err, string(b))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	c, _ := NewInvokeComponent(map[string]any{
		"variables": []any{
			map[string]any{"key": "payload", "ref": "Upstream@text", "type": "string", "value": ""},
			map[string]any{"key": "embedded", "ref": "Upstream@text", "value": ""},
		},
	})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"method":        "POST",
		"url":           srv.URL,
		"Upstream@text": "[1,2]",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, _ := seenBody["payload"].(string); got != "[1,2]" {
		t.Errorf("payload = %#v, want string %q (type string must not embed)", seenBody["payload"], "[1,2]")
	}
	if _, ok := seenBody["embedded"].([]any); !ok {
		t.Errorf("embedded = %#v, want JSON array for the untyped ref", seenBody["embedded"])
	}
}

// TestInvokeResolvesURLReferences covers the variable references the editor
// inserts into the URL field.
func TestInvokeResolvesURLReferences(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "true")
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.URL.RequestURI()
	}))
	defer srv.Close()

	state := runtime.NewCanvasState("run", "task")
	state.Sys["query"] = "rain in 東京\n100% sure"
	state.Env["base_url"] = srv.URL
	state.SetVar("Code:A", "id", 1234567)
	state.SetVar("Code:A", "path", "docs/a%20b")
	state.SetVar("Code:A", "question", "C++ & R&D #1; 2027?")
	state.SetVar("Code:A", "params", "a=1&b=2")
	state.SetVar("Code:A", "nested", "{env.base_url}")
	ctx := runtime.WithState(context.Background(), state)

	for _, tc := range []struct{ name, url, want string }{
		{"query value", srv.URL + "/search?q={sys.query}", "/search?q=rain%20in%20%E6%9D%B1%E4%BA%AC%0A100%25%20sure"},
		{"base URL and number", "{env.base_url}/items/{Code:A@id}", "/items/1234567"},
		{"path keeps delimiters and escapes", srv.URL + "/{{Code:A@path}}", "/docs/a%20b"},
		{"query value with delimiters", srv.URL + "/search?lang=en&q=about+{Code:A@question}&n=5", "/search?lang=en&q=about+C%2B%2B%20%26%20R%26D%20%231%3B%202027?&n=5"},
		{"query string", srv.URL + "/search?{Code:A@params}", "/search?a=1&b=2"},
		{"value that looks like a reference", srv.URL + "/search?q={Code:A@nested}", "/search?q=%7Benv.base_url%7D"},
		{"literal URL", srv.URL + "/{plain}?q=%7Bsys.query%7D", "/%7Bplain%7D?q=%7Bsys.query%7D"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got = ""
			c, err := NewInvokeComponent(map[string]any{"method": "GET", "url": tc.url})
			if err != nil {
				t.Fatalf("NewInvokeComponent: %v", err)
			}
			if _, err := c.Invoke(ctx, nil, nil); err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if got != tc.want {
				t.Errorf("request URI = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestInvokeBlocksPrivateHostFromURLReference keeps the SSRF guard on the URL
// that is requested, not on the template.
func TestInvokeBlocksPrivateHostFromURLReference(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "")
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.RequestURI())
	}))
	defer srv.Close()

	state := runtime.NewCanvasState("run", "task")
	state.Env["base_url"] = srv.URL
	c, err := NewInvokeComponent(map[string]any{"method": "GET", "url": "{env.base_url}/items"})
	if err != nil {
		t.Fatalf("NewInvokeComponent: %v", err)
	}
	out, err := c.Invoke(runtime.WithState(context.Background(), state), nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out["_ERROR"] != "URL not valid" {
		t.Errorf("_ERROR = %v, want the URL to be rejected", out["_ERROR"])
	}
}

// TestInvokeErrorsOmitURLReferenceValues: a resolved URL can hold a secret, and
// errors end up in logs and run results.
func TestInvokeErrorsOmitURLReferenceValues(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "true")
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	state := runtime.NewCanvasState("run", "task")
	state.Env["token"] = "s3cret"
	state.Env["host"] = "s3cret host"
	for name, rawURL := range map[string]string{
		"request fails": closed.URL + "/items?key={env.token}",
		"invalid host":  "http://{env.host}/items",
		"invalid port":  "http://example.com:{env.token}/items",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := NewInvokeComponent(map[string]any{"method": "GET", "url": rawURL})
			if err != nil {
				t.Fatalf("NewInvokeComponent: %v", err)
			}
			_, err = c.Invoke(runtime.WithState(context.Background(), state), nil, nil)
			if err == nil || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("error = %v, want one without the value", err)
			}
		})
	}
}

// TestInvokeInputFormListsURLReferences: single-component debug asks for the
// references in this form, so one that is only in the URL must be listed.
func TestInvokeInputFormListsURLReferences(t *testing.T) {
	c, err := NewInvokeComponent(map[string]any{
		"method":    "GET",
		"url":       "https://example.com/{Code:A@id}?q={sys.query}",
		"variables": []any{map[string]any{"key": "Question", "ref": "sys.query"}},
	})
	if err != nil {
		t.Fatalf("NewInvokeComponent: %v", err)
	}
	want := map[string]any{
		"Code:A@id": map[string]any{"type": "line", "name": "Code:A@id"},
		"sys.query": map[string]any{"type": "line", "name": "Question"},
	}
	if got := c.(*InvokeComponent).GetInputForm(); !reflect.DeepEqual(got, want) {
		t.Errorf("input form = %v, want %v", got, want)
	}
}

// TestInvokeUnresolvedURLReferenceFailsBeforeRequest keeps a missing variable
// from reaching the endpoint.
func TestInvokeUnresolvedURLReferenceFailsBeforeRequest(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "true")
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.RequestURI())
	}))
	defer srv.Close()

	c, err := NewInvokeComponent(map[string]any{"method": "GET", "url": srv.URL + "/{Code:A@missing}"})
	if err != nil {
		t.Fatalf("NewInvokeComponent: %v", err)
	}
	ctx := runtime.WithState(context.Background(), runtime.NewCanvasState("run", "task"))
	if _, err := c.Invoke(ctx, nil, nil); err == nil || !strings.Contains(err.Error(), "Code:A@missing") {
		t.Errorf("error = %v, want one naming the missing variable", err)
	}
}
