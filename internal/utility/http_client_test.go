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

package utility

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestHTTPClientPostJSONHeaders(t *testing.T) {
	for _, contentType := range []string{"", "text/plain"} {
		name := contentType
		if name == "" {
			name = "unset"
		}
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %q, want POST", r.Method)
				}
				if got := r.Header.Get("X-Client"); got != "shared" {
					t.Errorf("X-Client = %q, want shared", got)
				}
				wantType, wantBody := contentType, "plain body"
				if r.URL.Path == "/json" {
					wantType, wantBody = "application/json", `{"ok":true}`
				}
				if got := r.Header.Get("Content-Type"); got != wantType {
					t.Errorf("%s Content-Type = %q, want %q", r.URL.Path, got, wantType)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
				}
				if string(body) != wantBody {
					t.Errorf("%s body = %q, want %q", r.URL.Path, body, wantBody)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			addr := server.Listener.Addr().(*net.TCPAddr)
			builder := NewHTTPClientBuilder().WithHost(addr.IP.String()).WithPort(addr.Port).
				WithTimeout(5*time.Second).WithHeader("X-Client", "shared")
			if contentType != "" {
				builder.WithHeader("Content-Type", contentType)
			}
			client := builder.Build()
			defer client.httpClient.CloseIdleConnections()
			originalHeaders := client.GetHeaders()

			resp, err := client.PostJSON("/json", []byte(`{"ok":true}`))
			if err != nil {
				t.Fatal(err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			if got := client.GetHeaders(); !reflect.DeepEqual(got, originalHeaders) {
				t.Errorf("PostJSON changed client headers: got %v, want %v", got, originalHeaders)
			}

			resp, err = client.Post("/plain", []byte("plain body"))
			if err != nil {
				t.Fatal(err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHTTPClientPostJSONInvalidRequestPreservesHeaders(t *testing.T) {
	client := NewHTTPClientBuilder().WithHeader("Content-Type", "text/plain").Build()
	defer client.httpClient.CloseIdleConnections()
	originalHeaders := client.GetHeaders()
	resp, err := client.PostJSON("/invalid\npath", []byte(`{}`))
	if resp != nil {
		resp.Body.Close()
		t.Fatal("invalid request unexpectedly returned a response")
	}
	if err == nil {
		t.Fatal("invalid request unexpectedly succeeded")
	}
	if got := client.GetHeaders(); !reflect.DeepEqual(got, originalHeaders) {
		t.Errorf("failed PostJSON changed client headers: got %v, want %v", got, originalHeaders)
	}
}

func TestHTTPClientPostJSONConcurrentRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantType := "text/plain"
		if r.URL.Path == "/json" {
			wantType = "application/json"
		}
		if got := r.Header.Get("Content-Type"); got != wantType {
			t.Errorf("%s Content-Type = %q, want %q", r.URL.Path, got, wantType)
		}
		if got := r.Header.Get("X-Client"); got != "shared" {
			t.Errorf("X-Client = %q, want shared", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	addr := server.Listener.Addr().(*net.TCPAddr)
	client := NewHTTPClientBuilder().WithHost(addr.IP.String()).WithPort(addr.Port).
		WithTimeout(5*time.Second).WithHeader("Content-Type", "text/plain").
		WithHeader("X-Client", "shared").Build()
	defer client.httpClient.CloseIdleConnections()
	originalHeaders := client.GetHeaders()

	var wg sync.WaitGroup
	start := make(chan struct{})
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for iteration := 0; iteration < 10; iteration++ {
				var resp *http.Response
				var err error
				if (worker+iteration)%2 == 0 {
					resp, err = client.PostJSON("/json", []byte(`{}`))
				} else {
					resp, err = client.Post("/plain", []byte("plain body"))
				}
				if err != nil {
					t.Errorf("request failed: %v", err)
					return
				}
				if err := resp.Body.Close(); err != nil {
					t.Errorf("close response: %v", err)
				}
			}
		}(worker)
	}
	close(start)
	wg.Wait()
	if got := client.GetHeaders(); !reflect.DeepEqual(got, originalHeaders) {
		t.Errorf("concurrent requests changed client headers: got %v, want %v", got, originalHeaders)
	}
}

func TestHTTPClientIPv6Host(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	server := &httptest.Server{
		Listener: ln,
		Config: &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ipv6-ok"))
			}),
		},
	}
	server.Start()
	defer server.Close()

	addr := ln.Addr().(*net.TCPAddr)
	client := NewHTTPClientBuilder().WithHost(addr.IP.String()).WithPort(addr.Port).WithTimeout(5 * time.Second).Build()

	resp, err := client.Get("/health")
	if err != nil {
		t.Fatalf("Get over IPv6 host failed: %v (baseURL=%q)", err, client.GetBaseURL())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "ipv6-ok" {
		t.Fatalf("body = %q, want %q", string(body), "ipv6-ok")
	}

	// Already-bracketed IPv6 host must not double-bracket.
	bracketed := NewHTTPClientBuilder().WithHost("[::1]").WithPort(8080).Build()
	if got := bracketed.GetBaseURL(); got != "http://[::1]:8080" {
		t.Fatalf("GetBaseURL() = %q, want %q", got, "http://[::1]:8080")
	}
}

func TestHTTPClientSetSSLUpdatesTLSConfig(t *testing.T) {
	client := NewHTTPClientBuilder().Build()
	client.SetSSL(true)

	tr, ok := client.httpClient.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil {
		t.Fatalf("expected *http.Transport with TLSClientConfig")
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("SetSSL(true) left InsecureSkipVerify=true")
	}
}

func TestHTTPClientSetHeadersNilAllowsSubsequentSetHeader(t *testing.T) {
	client := NewHTTPClientBuilder().Build()
	client.SetHeaders(nil)
	client.SetHeader("X-Test", "1")
	if got := client.GetHeaders()["X-Test"]; got != "1" {
		t.Fatalf("X-Test = %q, want %q", got, "1")
	}
}
