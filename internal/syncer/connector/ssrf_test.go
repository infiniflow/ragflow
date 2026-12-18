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
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/common"
)

// withConnectorLoopbackTestHook enables the loopback test seam for the duration
// of a test so connectors can exercise the real HTTP path against httptest
// servers bound to loopback.
func withConnectorLoopbackTestHook(t *testing.T) {
	t.Helper()
	prev := connectorAllowLoopbackForTest
	connectorAllowLoopbackForTest = true
	t.Cleanup(func() { connectorAllowLoopbackForTest = prev })
}

func TestValidateConnectorURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want bool // true = accepted, false = rejected
	}{
		{name: "public literal ip", url: "http://8.8.8.8/x", want: true},
		{name: "loopback", url: "http://127.0.0.1/x", want: false},
		{name: "localhost", url: "http://localhost/x", want: false},
		{name: "cloud metadata", url: "http://169.254.169.254/latest/meta-data/", want: false},
		{name: "private 10/8", url: "http://10.0.0.5/x", want: false},
		{name: "private 192.168/16", url: "http://192.168.1.10/x", want: false},
		{name: "bad scheme", url: "ftp://8.8.8.8/x", want: false},
		{name: "missing host", url: "http://", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connectorAllowLoopbackForTest = false
			err := validateConnectorURL(tt.url)
			if tt.want && err != nil {
				t.Fatalf("validateConnectorURL(%q) = %v, want nil", tt.url, err)
			}
			if !tt.want && err == nil {
				t.Fatalf("validateConnectorURL(%q) = nil, want rejection", tt.url)
			}
		})
	}
}

func TestValidateConnectorURLLoopbackHookAllowsOnlyAllLoopback(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	if err := validateConnectorURL("http://127.0.0.1/x"); err != nil {
		t.Fatalf("loopback should be allowed with hook on: %v", err)
	}
	// A private address is still rejected even with the hook on.
	if err := validateConnectorURL("http://10.0.0.1/x"); err == nil {
		t.Fatalf("private address should be rejected even with hook on")
	}
}

func TestWebDAVConnectorRejectsInternalBaseURL(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })

	for _, base := range []string{"http://127.0.0.1/dav", "http://169.254.169.254/dav", "http://10.0.0.5/dav"} {
		c, err := NewWebDAVConnector(map[string]any{
			"base_url": base,
			"credentials": map[string]any{
				"username": "user",
				"password": "pass",
			},
		})
		if err != nil {
			t.Fatalf("NewWebDAVConnector(%q) failed: %v", base, err)
		}
		if err := c.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "non-public address") {
			t.Fatalf("Validate(%q) = %v, want non-public rejection", base, err)
		}
	}
}

func TestConfluenceConnectorRejectsInternalWikiBase(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })

	for _, base := range []string{"http://127.0.0.1", "http://169.254.169.254", "http://10.0.0.5"} {
		c, err := NewConfluenceConnector(map[string]any{
			"wiki_base": base,
			"is_cloud":  true,
			"credentials": map[string]any{
				"confluence_username":     "user@example.com",
				"confluence_access_token": "token",
			},
		})
		if err != nil {
			t.Fatalf("NewConfluenceConnector(%q) failed: %v", base, err)
		}
		if err := c.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "non-public address") {
			t.Fatalf("Validate(%q) = %v, want non-public rejection", base, err)
		}
	}
}

func TestJiraConnectorRejectsInternalBaseURL(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })

	for _, base := range []string{"http://127.0.0.1", "http://169.254.169.254", "http://10.0.0.5"} {
		c, err := NewJiraConnector(map[string]any{
			"base_url":    base,
			"project_key": "RAG",
			"credentials": map[string]any{
				"jira_api_token": "token",
			},
		})
		if err != nil {
			t.Fatalf("NewJiraConnector(%q) failed: %v", base, err)
		}
		if err := c.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "non-public address") {
			t.Fatalf("Validate(%q) = %v, want non-public rejection", base, err)
		}
	}
}

func TestConnectorRequestPinsRedirectHopAgainstDNSRebinding(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	origLookup := common.LookupHost
	lookups := 0
	common.LookupHost = func(host string) ([]string, error) {
		if host == "localhost" {
			lookups++
			if lookups == 1 {
				return []string{"127.0.0.1"}, nil
			}
			// A second resolution simulates DNS rebinding to a private address
			// after validation; the dial must never consult it.
			return []string{"10.0.0.5"}, nil
		}
		return origLookup(host)
	}
	t.Cleanup(func() { common.LookupHost = origLookup })

	var targetHit atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit.Store(true)
	}))
	defer target.Close()
	targetPort := strings.TrimPrefix(target.URL, "http://127.0.0.1:")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost:"+targetPort+"/final", http.StatusFound)
	}))
	defer source.Close()

	resp, err := connectorRequest(context.Background(), connectorRequestOptions{
		Method:       http.MethodGet,
		RawURL:       source.URL,
		Timeout:      webdavRequestTimeout,
		MaxRedirects: 5,
	})
	if err != nil {
		t.Fatalf("connectorRequest: %v", err)
	}
	resp.Body.Close()
	if !targetHit.Load() {
		t.Fatalf("redirect target was not reached via its pinned address")
	}
	if lookups != 1 {
		t.Fatalf("LookupHost(localhost) called %d times, want 1 (the redirect hop dial must reuse the validated pin, not re-resolve)", lookups)
	}
}

func TestConnectorRequestHeaderTimeoutLeavesTheBodyToTheCaller(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(w, "slow body")
	}))
	defer server.Close()

	resp, err := connectorRequest(context.Background(), connectorRequestOptions{
		Method:        http.MethodGet,
		RawURL:        server.URL,
		HeaderTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("connectorRequest: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "slow body" {
		t.Fatalf("body = %q, want %q", string(body), "slow body")
	}
}

func TestConnectorRequestBoundsTheResponseHeaderWait(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}))
	defer server.Close()

	resp, err := connectorRequest(context.Background(), connectorRequestOptions{
		Method:        http.MethodGet,
		RawURL:        server.URL,
		HeaderTimeout: 50 * time.Millisecond,
	})
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("connectorRequest succeeded despite a response header wait past the header timeout")
	}
}

func TestConnectorRequestAppliesHeaderTimeoutToAClonedTransport(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}))
	defer server.Close()

	// A connector with custom TLS/CA settings supplies its own transport, the
	// path taken when ca_cert_path is configured.
	base := &http.Client{Transport: &http.Transport{}}
	resp, err := connectorRequest(context.Background(), connectorRequestOptions{
		Method:        http.MethodGet,
		RawURL:        server.URL,
		HeaderTimeout: 50 * time.Millisecond,
		Base:          base,
	})
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("connectorRequest succeeded despite a response header wait past the header timeout on a cloned transport")
	}
}

func TestConnectorRequestKeepsAShorterClonedHeaderTimeout(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}))
	defer server.Close()

	base := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 20 * time.Millisecond}}
	resp, err := connectorRequest(context.Background(), connectorRequestOptions{
		Method:        http.MethodGet,
		RawURL:        server.URL,
		HeaderTimeout: time.Second,
		Base:          base,
	})
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("connectorRequest widened the base transport's shorter response header timeout")
	}
}

func TestConnectorRequestUsesProxyWithPinnedHTTPTarget(t *testing.T) {
	withConnectorLoopbackTestHook(t)

	type observedRequest struct {
		urlHost string
	}
	observed := make(chan observedRequest, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed <- observedRequest{urlHost: r.URL.Host}
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}

	const rawURL = "http://docs.example.test:8123/file"
	base := &http.Client{Transport: &http.Transport{Proxy: func(req *http.Request) (*url.URL, error) {
		if req.URL.Host != "docs.example.test:8123" {
			t.Errorf("proxy selection saw rewritten host %q", req.URL.Host)
		}
		return proxyURL, nil
	}}}
	hostHeader := make(chan string, 1)
	trace := &httptrace.ClientTrace{WroteHeaderField: func(key string, values []string) {
		if strings.EqualFold(key, "Host") && len(values) > 0 {
			hostHeader <- values[0]
		}
	}}
	ctx := httptrace.WithClientTrace(context.Background(), trace)
	resp, err := connectorRequest(ctx, connectorRequestOptions{
		Method:  http.MethodGet,
		RawURL:  rawURL,
		Timeout: webdavRequestTimeout,
		Base:    base,
		Validate: func(string) (string, net.IP, error) {
			return "docs.example.test", net.ParseIP("203.0.113.9"), nil
		},
	})
	if err != nil {
		t.Fatalf("connectorRequest: %v", err)
	}
	resp.Body.Close()

	got := <-observed
	if got.urlHost != "203.0.113.9:8123" {
		t.Errorf("proxy target URL host = %q, want pinned IP", got.urlHost)
	}
	select {
	case got := <-hostHeader:
		if got != "docs.example.test:8123" {
			t.Errorf("HTTP Host header = %q, want original host", got)
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP request did not write the origin Host header")
	}
	if resp.Request.URL.String() != rawURL {
		t.Errorf("response request URL = %q, want original URL %q", resp.Request.URL, rawURL)
	}
}

func TestConnectorRequestUsesHTTPSConnectToPinnedIPAndPreservesOrigin(t *testing.T) {
	withConnectorLoopbackTestHook(t)

	type observedRequest struct {
		host       string
		serverName string
	}
	observed := make(chan observedRequest, 1)
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverName := ""
		if r.TLS != nil {
			serverName = r.TLS.ServerName
		}
		observed <- observedRequest{host: r.Host, serverName: serverName}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	targetURL, err := url.Parse(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	targetPort := targetURL.Port()

	connectTarget := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		connectTarget <- r.Host
		clientConn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack proxy connection: %v", err)
			return
		}
		defer clientConn.Close()
		targetConn, err := net.Dial("tcp", r.Host)
		if err != nil {
			t.Errorf("dial CONNECT target %q: %v", r.Host, err)
			return
		}
		defer targetConn.Close()
		if _, err := io.WriteString(rw, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			t.Errorf("write CONNECT response: %v", err)
			return
		}
		if err := rw.Flush(); err != nil {
			t.Errorf("flush CONNECT response: %v", err)
			return
		}
		go func() {
			_, _ = io.Copy(targetConn, rw)
		}()
		_, _ = io.Copy(clientConn, targetConn)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}

	rawURL := "https://docs.example.test:" + targetPort + "/file"
	base := &http.Client{Transport: &http.Transport{
		Proxy:           func(req *http.Request) (*url.URL, error) { return proxyURL, nil },
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // Test certificate only.
	}}
	resp, err := connectorRequest(context.Background(), connectorRequestOptions{
		Method:  http.MethodGet,
		RawURL:  rawURL,
		Timeout: webdavRequestTimeout,
		Base:    base,
		Validate: func(string) (string, net.IP, error) {
			return "docs.example.test", net.ParseIP("127.0.0.1"), nil
		},
	})
	if err != nil {
		t.Fatalf("connectorRequest: %v", err)
	}
	resp.Body.Close()

	if got := <-connectTarget; got != "127.0.0.1:"+targetPort {
		t.Errorf("CONNECT target = %q, want validated IP and port", got)
	}
	got := <-observed
	if got.host != "docs.example.test:"+targetPort {
		t.Errorf("TLS request Host = %q, want original host", got.host)
	}
	if got.serverName != "docs.example.test" {
		t.Errorf("TLS SNI = %q, want original hostname", got.serverName)
	}
}

func TestConnectorRequestRejectsCrossOriginBodyRedirect(t *testing.T) {
	withConnectorLoopbackTestHook(t)

	var targetHit atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit.Store(true)
	}))
	defer target.Close()
	targetPort := strings.TrimPrefix(target.URL, "http://127.0.0.1:")

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, "http://127.0.0.1:"+targetPort+"/final", http.StatusTemporaryRedirect)
		case "/same":
			http.Redirect(w, r, "/same-final", http.StatusTemporaryRedirect)
		case "/same-final":
			got, _ := io.ReadAll(r.Body)
			if string(got) != "secret=abc" {
				t.Errorf("same-origin 307 body = %q, want forwarded body", got)
			}
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer source.Close()

	opts := func(path string) connectorRequestOptions {
		return connectorRequestOptions{
			Method:       http.MethodPost,
			RawURL:       source.URL + path,
			Body:         []byte("secret=abc"),
			Headers:      map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
			Timeout:      webdavRequestTimeout,
			MaxRedirects: 5,
		}
	}

	// A 307 to a different origin must not forward the credential-bearing body.
	crossResp, err := connectorRequest(context.Background(), opts("/cross"))
	if crossResp != nil {
		crossResp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "different origin") {
		t.Fatalf("cross-origin body redirect err = %v, want rejection", err)
	}
	if targetHit.Load() {
		t.Fatalf("cross-origin 307 target must not be reached")
	}

	// A same-origin 307 still preserves the request body.
	resp, err := connectorRequest(context.Background(), opts("/same"))
	if err != nil {
		t.Fatalf("same-origin 307: %v", err)
	}
	resp.Body.Close()
}

func TestAssertConnectorURLSafeHTTPS(t *testing.T) {
	orig := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		return []string{"93.184.216.34"}, nil
	}
	t.Cleanup(func() { common.LookupHost = orig })

	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })

	// HTTPS public URLs pass.
	if _, _, err := assertConnectorURLSafeHTTPS("https://api.example.com/v1"); err != nil {
		t.Fatalf("https should be allowed: %v", err)
	}
	// Plain-HTTP (non-loopback) is rejected so credentials stay off the wire.
	if _, _, err := assertConnectorURLSafeHTTPS("http://api.example.com/v1"); err == nil {
		t.Fatalf("plain http should be rejected")
	}
	// Loopback HTTP is rejected outside the test hook.
	if _, _, err := assertConnectorURLSafeHTTPS("http://127.0.0.1:8080/v1"); err == nil {
		t.Fatalf("loopback http should be rejected outside the test hook")
	}

	// Loopback HTTP is permitted under the test hook (httptest servers).
	withConnectorLoopbackTestHook(t)
	if _, _, err := assertConnectorURLSafeHTTPS("http://127.0.0.1:8080/v1"); err != nil {
		t.Fatalf("loopback http should be allowed under the test hook: %v", err)
	}
	// But a plain-http non-loopback target is still rejected even under the hook.
	if _, _, err := assertConnectorURLSafeHTTPS("http://api.example.com/v1"); err == nil {
		t.Fatalf("plain http should still be rejected under the test hook")
	}
}

func TestConnectorStripAuthHeadersRemovesCredentials(t *testing.T) {
	headers := map[string]string{
		"Authorization":   "Bearer tok",
		"PRIVATE-TOKEN":   "gitlab-tok",
		"X-API-Key":       "key",
		"X-Auth-Token":    "auth",
		"Content-Type":    "application/json",
		"X-Custom-Header": "keep",
	}
	stripped := connectorStripAuthHeaders(headers)
	for _, k := range []string{"Authorization", "PRIVATE-TOKEN", "X-API-Key", "X-Auth-Token"} {
		if _, ok := stripped[k]; ok {
			t.Fatalf("sensitive header %q was not stripped", k)
		}
	}
	for _, k := range []string{"Content-Type", "X-Custom-Header"} {
		if stripped[k] == "" {
			t.Fatalf("non-sensitive header %q was stripped", k)
		}
	}
}

// ---------------------------------------------------------------------------
// Host-type SSRF guards (IMAP / MySQL / PostgreSQL / S3-compatible)
// ---------------------------------------------------------------------------

// TestAssertConnectorHostSafe checks the strict host guard used by
// MySQL, PostgreSQL, and IMAP when ALLOW_ANY_HOST is unset.
func TestAssertConnectorHostSafe(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })

	tests := []struct {
		name string
		host string
		want bool // true = accepted, false = rejected
	}{
		{name: "public literal ip", host: "8.8.8.8", want: true},
		{name: "loopback", host: "127.0.0.1", want: false},
		{name: "localhost", host: "localhost", want: false},
		{name: "cloud metadata", host: "169.254.169.254", want: false},
		{name: "private 10/8", host: "10.0.0.5", want: false},
		{name: "private 192.168/16", host: "192.168.1.10", want: false},
		{name: "unspecified", host: "0.0.0.0", want: false},
		{name: "empty", host: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip, err := assertConnectorHostSafe(tt.host)
			if tt.want && err != nil {
				t.Fatalf("assertConnectorHostSafe(%q) = %v, want nil", tt.host, err)
			}
			if tt.want && (ip == nil || ip.String() != "8.8.8.8") {
				t.Fatalf("assertConnectorHostSafe(%q) = %v, want 8.8.8.8", tt.host, ip)
			}
			if !tt.want && err == nil {
				t.Fatalf("assertConnectorHostSafe(%q) = nil, want rejection", tt.host)
			}
		})
	}
}

// TestAssertConnectorHostSafeLoopbackHookAllowsOnlyLoopback checks that
// the unit-test loopback hook does not allow other private addresses.
func TestAssertConnectorHostSafeLoopbackHookAllowsOnlyLoopback(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	withConnectorLoopbackTestHook(t)
	if _, err := assertConnectorHostSafe("127.0.0.1"); err != nil {
		t.Fatalf("loopback should be allowed with hook on: %v", err)
	}
	if _, err := assertConnectorHostSafe("localhost"); err != nil {
		t.Fatalf("localhost should be allowed with hook on: %v", err)
	}
	// Private / metadata addresses are still rejected even with the hook on.
	if _, err := assertConnectorHostSafe("10.0.0.1"); err == nil {
		t.Fatalf("private address should be rejected even with hook on")
	}
	if _, err := assertConnectorHostSafe("169.254.169.254"); err == nil {
		t.Fatalf("metadata address should be rejected even with hook on")
	}
}

// TestAssertConnectorHostSafeHonorsAllowAnyHost checks that a private
// connector host is pinned when ALLOW_ANY_HOST is set, and that URL
// connector checks honor the same opt-in.
func TestAssertConnectorHostSafeHonorsAllowAnyHost(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "1")
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })

	orig := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		if ip := net.ParseIP(host); ip != nil {
			return []string{ip.String()}, nil
		}
		if host == "host.docker.internal" || host == "localhost" {
			return []string{"192.168.65.254"}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	t.Cleanup(func() { common.LookupHost = orig })

	ip, err := assertConnectorHostSafe("host.docker.internal")
	if err != nil {
		t.Fatalf("assertConnectorHostSafe(host.docker.internal) = %v, want nil", err)
	}
	if ip == nil || ip.String() != "192.168.65.254" {
		t.Fatalf("assertConnectorHostSafe(host.docker.internal) = %v, want 192.168.65.254", ip)
	}

	literal, err := assertConnectorHostSafe("10.0.0.5")
	if err != nil || literal == nil || literal.String() != "10.0.0.5" {
		t.Fatalf("assertConnectorHostSafe(10.0.0.5) = %v, %v", literal, err)
	}
	if _, err = assertConnectorHostSafe("missing.internal"); err == nil {
		t.Fatal("unresolvable host must still fail when ALLOW_ANY_HOST is set")
	}
	for _, rawURL := range []string{"http://10.0.0.5/x", "http://host.docker.internal/x", "http://localhost/x"} {
		if err = validateConnectorURL(rawURL); err != nil {
			t.Fatalf("validateConnectorURL(%q) = %v, want nil when ALLOW_ANY_HOST is set", rawURL, err)
		}
	}
	for _, rawURL := range []string{"ftp://10.0.0.5/x", "http:///path", "http://missing.internal/x"} {
		if err = validateConnectorURL(rawURL); err == nil {
			t.Fatalf("validateConnectorURL(%q) must still fail when ALLOW_ANY_HOST is set", rawURL)
		}
	}
}

// TestConnectorHostSSRFDNSRebinding closes the host-type TOCTOU window: after
// the guard validates a public host, the dial must be pinned to the validated
// IP and never re-resolve the hostname. The guard seam is stubbed to simulate
// "validates to a public IP" while the dial helper is pointed at a loopback
// listener.
func TestMySQLPinnedDialConnectsToPinnedIP(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	dial := mysqlPinnedDial(net.ParseIP("127.0.0.1"), port)
	// The driver passes the DSN host (attacker-controlled); the pinned dialer
	// must ignore it and connect to pinIP:port.
	conn, err := dial(context.Background(), "attacker.example:9999")
	if err != nil {
		t.Fatalf("pinned dial did not reach the pinned listener: %v", err)
	}
	_ = conn.Close()
}

func TestPostgresPinnedDialConnectsToPinnedIP(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	dial := postgresPinnedDial(net.ParseIP("127.0.0.1"), portStr, time.Second)
	conn, err := dial(context.Background(), "tcp", "attacker.example:9999")
	if err != nil {
		t.Fatalf("pinned dial did not reach the pinned listener: %v", err)
	}
	_ = conn.Close()
}

// TestDialRealIMAPClientPinsToLoopback verifies the IMAP production dial is
// SSRF-guarded and pinned: under the test hook it connects to the loopback
// listener (failing only at the TLS handshake, never at the TCP dial), proving
// the dial target is the validated IP rather than a re-resolved hostname.
func TestDialRealIMAPClientPinsToLoopback(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	_, err = dialRealIMAPClient(context.Background(), "127.0.0.1", port, "user", "pass")
	if err == nil {
		t.Fatalf("expected a TLS handshake failure against a plain TCP listener")
	}
	if strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("dial was not pinned to the loopback listener: %v", err)
	}
}

// TestDialRealIMAPClientRejectsPrivateHost verifies IMAP config-time validation
// rejects a non-public host before any dial.
func TestDialRealIMAPClientRejectsPrivateHost(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })
	_, err := dialRealIMAPClient(context.Background(), "10.0.0.5", 993, "user", "pass")
	if err == nil || !strings.Contains(err.Error(), "public address") {
		t.Fatalf("dialRealIMAPClient(10.0.0.5) = %v, want public-address rejection", err)
	}
}

func TestMySQLConnectorValidateRejectsPrivateHost(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })
	c, err := NewMySQLConnector(map[string]any{
		"host":     "10.0.0.5",
		"port":     "3306",
		"database": "db",
		"credentials": map[string]any{
			"username": "root",
			"password": "secret",
		},
	})
	if err != nil {
		t.Fatalf("NewMySQLConnector: %v", err)
	}
	if err := c.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "public address") {
		t.Fatalf("Validate(10.0.0.5) = %v, want public-address rejection", err)
	}
}

func TestPostgreSQLConnectorValidateRejectsPrivateHost(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })
	c, err := NewPostgreSQLConnector(map[string]any{
		"host":     "10.0.0.5",
		"port":     "5432",
		"database": "db",
		"credentials": map[string]any{
			"username": "postgres",
			"password": "secret",
		},
	})
	if err != nil {
		t.Fatalf("NewPostgreSQLConnector: %v", err)
	}
	if err := c.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "public address") {
		t.Fatalf("Validate(10.0.0.5) = %v, want public-address rejection", err)
	}
}

// TestMySQLConnectorOpenAllowsLoopbackUnderHook verifies the loopback test hook
// lets host-based connectors build a client against a local listener; sql.Open
// is lazy so no server is required.
func TestMySQLConnectorOpenAllowsLoopbackUnderHook(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	c, err := NewMySQLConnector(map[string]any{
		"host":     "127.0.0.1",
		"port":     "3306",
		"database": "db",
		"credentials": map[string]any{
			"username": "root",
			"password": "secret",
		},
	})
	if err != nil {
		t.Fatalf("NewMySQLConnector: %v", err)
	}
	db, err := c.open()
	if err != nil {
		t.Fatalf("open with loopback host under hook: %v", err)
	}
	_ = db.Close()
}

func TestPostgreSQLConnectorOpenAllowsLoopbackUnderHook(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	c, err := NewPostgreSQLConnector(map[string]any{
		"host":     "127.0.0.1",
		"port":     "5432",
		"database": "db",
		"credentials": map[string]any{
			"username": "postgres",
			"password": "secret",
		},
	})
	if err != nil {
		t.Fatalf("NewPostgreSQLConnector: %v", err)
	}
	db, err := c.open()
	if err != nil {
		t.Fatalf("open with loopback host under hook: %v", err)
	}
	_ = db.Close()
}

// TestValidateS3CompatibleEndpointSSRF verifies the user-controlled endpoint
// is rejected when it resolves to non-public addresses or uses plain HTTP, and
// that plain-HTTP loopback is allowed only under the test hook.
func TestValidateS3CompatibleEndpointSSRF(t *testing.T) {
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })
	for _, endpoint := range []string{"https://10.0.0.5", "https://169.254.169.254", "https://127.0.0.1", "http://8.8.8.8"} {
		if err := validateS3CompatibleEndpoint(endpoint); err == nil {
			t.Fatalf("endpoint %q should be rejected", endpoint)
		}
	}
	if err := validateS3CompatibleEndpoint("https://8.8.8.8"); err != nil {
		t.Fatalf("public HTTPS endpoint should be allowed: %v", err)
	}
	withConnectorLoopbackTestHook(t)
	if err := validateS3CompatibleEndpoint("http://127.0.0.1"); err != nil {
		t.Fatalf("loopback endpoint should be allowed under the test hook: %v", err)
	}
	if err := validateS3CompatibleEndpoint("http://8.8.8.8"); err == nil {
		t.Fatalf("public plain-HTTP endpoint should be rejected under the test hook")
	}
}

// TestS3PinnedTransportPinsDial verifies the S3-compatible transport validates
// and pins every outbound dial against the SSRF guard.
func TestS3PinnedTransportPinsDial(t *testing.T) {
	transport := s3PinnedHTTPClient().Transport.(*http.Transport)

	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })
	if _, err := transport.DialContext(context.Background(), "tcp", "127.0.0.1:9999"); err == nil {
		t.Fatalf("loopback dial should be rejected without the test hook")
	}

	withConnectorLoopbackTestHook(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	conn, err := transport.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("pinned dial did not reach the listener: %v", err)
	}
	_ = conn.Close()
}

// TestS3PinnedHTTPClientRedirectPolicy locks in the SDK-faithful redirect
// policy: 301/302/303 are returned to the AWS SDK (which re-signs and retries
// S3 region redirects) instead of being auto-followed by http.Client, while
// method-preserving 307/308 are followed like the SDK default.
func TestS3PinnedHTTPClientRedirectPolicy(t *testing.T) {
	client := s3PinnedHTTPClient()
	if client.CheckRedirect == nil {
		t.Fatalf("s3PinnedHTTPClient must set CheckRedirect so the AWS SDK processes 3xx itself")
	}
	req, err := http.NewRequest(http.MethodGet, "https://bucket.s3.example.com/obj", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
		req.Response = &http.Response{StatusCode: code, Request: req}
		if err := client.CheckRedirect(req, nil); err != http.ErrUseLastResponse {
			t.Fatalf("CheckRedirect(%d) = %v, want http.ErrUseLastResponse", code, err)
		}
	}
	for _, code := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		req.Response = &http.Response{StatusCode: code, Request: req}
		if err := client.CheckRedirect(req, nil); err != nil {
			t.Fatalf("CheckRedirect(%d) = %v, want nil (follow)", code, err)
		}
	}
}

// TestS3PinnedHTTPClientRedirectRequiresHTTPS verifies a followed 307/308 hop
// cannot downgrade the signed request to plain HTTP: the dial-time pin only
// sees the host, so CheckRedirect must reject a non-HTTPS destination, with
// loopback excepted under the test hook.
func TestS3PinnedHTTPClientRedirectRequiresHTTPS(t *testing.T) {
	client := s3PinnedHTTPClient()
	prev, err := http.NewRequest(http.MethodGet, "https://bucket.s3.example.com/obj", nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, dest string, wantFollow bool) {
		t.Helper()
		for _, code := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			next, err := http.NewRequest(http.MethodGet, dest, nil)
			if err != nil {
				t.Fatal(err)
			}
			next.Response = &http.Response{StatusCode: code, Request: prev}
			err = client.CheckRedirect(next, []*http.Request{prev})
			if wantFollow && err != nil {
				t.Fatalf("CheckRedirect(%d -> %s) = %v, want nil (follow)", code, dest, err)
			}
			if !wantFollow && (err == nil || err == http.ErrUseLastResponse) {
				t.Fatalf("CheckRedirect(%d -> %s) = %v, want a scheme error", code, dest, err)
			}
		}
	}

	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = false })
	check(t, "http://8.8.8.8/x", false)
	check(t, "https://8.8.8.8/x", true)
	// Other redirects still go back to the SDK whatever their scheme.
	for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
		next, err := http.NewRequest(http.MethodGet, "http://8.8.8.8/x", nil)
		if err != nil {
			t.Fatal(err)
		}
		next.Response = &http.Response{StatusCode: code, Request: prev}
		if err := client.CheckRedirect(next, []*http.Request{prev}); err != http.ErrUseLastResponse {
			t.Fatalf("CheckRedirect(%d -> http://8.8.8.8/x) = %v, want http.ErrUseLastResponse", code, err)
		}
	}

	withConnectorLoopbackTestHook(t)
	check(t, "http://8.8.8.8/x", false)
	check(t, "http://127.0.0.1/x", true)
}
