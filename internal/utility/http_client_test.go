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
