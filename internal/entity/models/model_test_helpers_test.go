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

package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/common"
)

// withSSRFBypass enables the test-only SSRF bypass for the duration of a test
// and restores the previous value in t.Cleanup. Driver tests exercise request
// and response logic against httptest servers bound to 127.0.0.1, which the
// strict SSRF guard (NewDriverHTTPClient(false)) rejects. SSRF enforcement has
// its own dedicated coverage in internal/utility/ssrf_test.go.
func withSSRFBypass(t *testing.T) {
	t.Helper()
	t.Setenv(common.EnvAllowAnyHost, "true")
}

// assertProviderRequest checks the test API key and the headers a provider
// sends on every request.
func assertProviderRequest(t *testing.T, r *http.Request, headers map[string]string) {
	t.Helper()
	if got, want := r.Header.Get("Authorization"), "Bearer "+testAPIKey; got != want {
		t.Errorf("%s: Authorization=%q, want %q", r.URL.Path, got, want)
	}
	for header, want := range headers {
		if got := r.Header.Get(header); got != want {
			t.Errorf("%s: %s=%q, want %q", r.URL.Path, header, got, want)
		}
	}
}

// assertListedModels compares a model list entry by entry.
func assertListedModels(t *testing.T, got, want []ListModelResponse) {
	t.Helper()
	if names, wantNames := joinModelNames(got, ","), joinModelNames(want, ","); names != wantNames {
		t.Fatalf("models=%s, want %s", names, wantNames)
	}
	for i, model := range got {
		if !reflect.DeepEqual(model, want[i]) {
			fields, _ := json.Marshal(model)
			t.Errorf("%s: %s inferred=%t", model.Name, fields, model.ModelTypesInferred)
		}
	}
}

func newStaticBodyServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return newStaticServer(t, "/", http.StatusOK, body)
}

// newStaticServer gives every request that matches the pattern the same answer.
// Other requests are not found.
func newStaticServer(t *testing.T, pattern string, status int, body string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func requireNoSuchMethod(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected no such method error, got nil", name)
	}
	if !strings.Contains(err.Error(), "no such method") {
		t.Fatalf("%s: expected no such method error, got %v", name, err)
	}
}

type errorTestCase struct {
	name string
	run  func() error
	want string
}

func runErrorTests(t *testing.T, tests []errorTestCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected %q error, got %v", tt.want, err)
			}
		})
	}
}
