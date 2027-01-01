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
	"slices"
	"strings"
	"sync"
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

// recordedRequest is one request a recording server received.
type recordedRequest struct {
	Method string
	Path   string
	Header http.Header
	Body   map[string]any
}

// requestRecorder keeps the requests a recording server received.
type requestRecorder struct {
	mu       sync.Mutex
	requests []recordedRequest
}

// Requests returns the requests received so far, oldest first.
func (r *requestRecorder) Requests() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

// newRecordingJSONServer answers every request with payload encoded as JSON
// and records each request, so a driver test asserts what was sent once the
// call has returned. A request body that is not a JSON object is recorded
// without a body.
func newRecordingJSONServer(t *testing.T, payload any) (*httptest.Server, *requestRecorder) {
	t.Helper()
	recorder := &requestRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := recordedRequest{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone()}
		_ = json.NewDecoder(r.Body).Decode(&seen.Body)
		recorder.mu.Lock()
		recorder.requests = append(recorder.requests, seen)
		recorder.mu.Unlock()
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(server.Close)
	return server, recorder
}

// modelListPayload is a GET /models answer that lists the given entries: an
// empty list when there are none.
func modelListPayload(entries ...map[string]any) map[string]any {
	return map[string]any{"data": append([]map[string]any{}, entries...)}
}

// chatCompletionPayload is a chat completion answer with one message and the
// token usage of the call.
func chatCompletionPayload(answer string, promptTokens, completionTokens int) map[string]any {
	return map[string]any{
		"id":      "chat-test",
		"choices": []map[string]any{{"message": map[string]any{"content": answer}}},
		"usage": map[string]any{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		},
	}
}

// initProviderCatalog loads the named bundled provider files into the provider
// manager for one test.
func initProviderCatalog(t *testing.T, configFileNames ...string) {
	t.Helper()
	dir, restore := setupProviderTestDir(t, configFileNames...)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
}
