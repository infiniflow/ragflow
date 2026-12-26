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
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func writeMinerUHealth(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok","version":"4.0.12"}`))
}

func TestMinerULocalParseFileResolvesServerURLFromProviderAPIKey(t *testing.T) {
	var gotServerURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotServerURL = r.FormValue("server_url")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"task_id":"task-1"}}`))
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	apiKey := `{"mineru_backend":"vlm-http-client","mineru_server_url":"http://vllm:30000"}`
	apiConfig := &APIConfig{
		BaseURL: &baseURL,
		ApiKey:  &apiKey,
	}
	backend := "vlm-http-client"
	_, err := driver.ParseFile(context.Background(), &backend, []byte("%PDF-1.4"), nil, apiConfig, &ParseFileConfig{}, nil)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if gotServerURL != "http://vllm:30000" {
		t.Fatalf("server_url = %q, want http://vllm:30000", gotServerURL)
	}
}

func TestMinerULocalParseFileRequestOverridesProviderJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(10 << 20)
		if r.FormValue("server_url") != "http://override:9" {
			http.Error(w, "bad server_url", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"task_id":"task-2"}`))
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	apiKey := `{"mineru_server_url":"http://vllm:30000"}`
	apiConfig := &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey}
	cfg := &ParseFileConfig{ServerURL: "http://override:9"}
	_, err := driver.ParseFile(context.Background(), nil, []byte("x"), nil, apiConfig, cfg, nil)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
}

// Ensure multipart field names stay stable (regression guard).
func TestMinerULocalParseFileMultipartFieldNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		names := map[string]bool{}
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			names[part.FormName()] = true
			_ = part.Close()
		}
		if !names["files"] || !names["backend"] {
			http.Error(w, "missing fields", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"task_id":"t"}}`))
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	backend := "pipeline"
	_, err := driver.ParseFile(context.Background(), &backend, []byte("data"), nil, &APIConfig{BaseURL: &baseURL}, nil, nil)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
}

func TestMinerULocalCheckConnectionPlainKey(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		writeMinerUHealth(w)
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	apiKey := "plain-secret"
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	if gotAuth != "Bearer plain-secret" {
		t.Fatalf("Authorization = %q, want Bearer plain-secret", gotAuth)
	}
}

// Provider JSON config carries no bearer token unless mineru_api_key /
// access_token is present — the health probe must not send the raw payload.
func TestMinerULocalCheckConnectionJSONConfigNoBearer(t *testing.T) {
	var gotAuth string
	var authSeen bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, authSeen = r.Header["Authorization"]
		writeMinerUHealth(w)
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	apiKey := `{"mineru_backend":"vlm-http-client","mineru_server_url":"http://vllm:30000"}`
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	if authSeen && gotAuth != "" {
		t.Fatalf("unexpected Authorization header %q for JSON config without token", gotAuth)
	}
}

func TestMinerULocalCheckConnectionRejectsNonMinerU(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL})
	if err == nil || !strings.Contains(err.Error(), "not a MinerU service") {
		t.Fatalf("CheckConnection on 404 = %v, want not a MinerU service", err)
	}
	if _, listErr := driver.ListModels(context.Background(), &APIConfig{BaseURL: &baseURL}); listErr == nil {
		t.Fatal("ListModels on a non-MinerU server: expected error")
	}
}

func TestMinerULocalCheckConnectionAuthFailure(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "denied", code)
		}))
		baseURL := server.URL
		driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
		apiKey := "wrong-key"
		err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey})
		server.Close()
		if err == nil {
			t.Fatalf("CheckConnection on HTTP %d: expected error", code)
		}
	}
}

func TestMinerULocalCheckConnectionUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	baseURL := server.URL
	server.Close()

	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL}); err == nil {
		t.Fatal("CheckConnection against a closed server: expected error")
	}
}

func TestMinerULocalCheckConnectionUsesMinerUAPIServerFromAPIKeyJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
			return
		}
		writeMinerUHealth(w)
	}))
	defer server.Close()

	empty := ""
	apiKey := `{"mineru_apiserver":"` + server.URL + `"}`
	driver := NewMinerLocalUModel(map[string]string{"default": ""}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &empty, ApiKey: &apiKey}); err != nil {
		t.Fatalf("CheckConnection with mineru_apiserver in api_key JSON: %v", err)
	}
}

func TestMinerULocalOCRFileDelegatesToCheckConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMinerUHealth(w)
	}))
	defer server.Close()

	baseURL := server.URL
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	res, err := driver.OCRFile(context.Background(), nil, nil, nil, &APIConfig{BaseURL: &baseURL}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if res == nil {
		t.Fatal("OCRFile returned nil response")
	}
}

// TestMinerULocalCheckConnectionCustomPathPrefix covers issue #22327: a
// proxy-mounted MinerU base URL keeps its prefix on both health probes.
func TestMinerULocalCheckConnectionCustomPathPrefix(t *testing.T) {
	var gotPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		if r.URL.Path == "/model/proxy/55/v1/health" || r.URL.Path == "/model/proxy/55/health" {
			writeMinerUHealth(w)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	baseURL := server.URL + "/model/proxy/55/"
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("CheckConnection with custom path prefix: %v (paths: %v)", err, gotPaths)
	}
	if len(gotPaths) == 0 || gotPaths[0] != "/model/proxy/55/v1/health" {
		t.Fatalf("first probe path = %v, want /model/proxy/55/v1/health", gotPaths)
	}
}

// TestMinerULocalCheckConnectionCustomPathPrefixLegacyFallback verifies the
// fallback /health probe keeps the proxy prefix when /v1/health is absent.
func TestMinerULocalCheckConnectionCustomPathPrefixLegacyFallback(t *testing.T) {
	var gotPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		if r.URL.Path == "/model/proxy/55/health" {
			writeMinerUHealth(w)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	baseURL := server.URL + "/model/proxy/55/"
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("CheckConnection with custom path prefix fallback: %v (paths: %v)", err, gotPaths)
	}
	want := []string{"/model/proxy/55/v1/health", "/model/proxy/55/health"}
	if len(gotPaths) != len(want) {
		t.Fatalf("probe paths = %v, want %v", gotPaths, want)
	}
	for i := range want {
		if gotPaths[i] != want[i] {
			t.Fatalf("probe paths = %v, want %v", gotPaths, want)
		}
	}
}

// TestMinerULocalCheckConnectionPreservesQueryTrailingSlash verifies that a
// configured query value ending in "/" reaches the probe unchanged.
func TestMinerULocalCheckConnectionPreservesQueryTrailingSlash(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/v1/health" {
			http.NotFound(w, r)
			return
		}
		gotQuery = r.URL.RawQuery
		writeMinerUHealth(w)
	}))
	defer server.Close()

	baseURL := server.URL + "/prefix?token=a/b/"
	driver := NewMinerLocalUModel(map[string]string{"default": baseURL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	if err := driver.CheckConnection(context.Background(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("CheckConnection with query: %v", err)
	}
	if gotQuery != "token=a/b/" {
		t.Fatalf("probe query = %q, want token=a/b/", gotQuery)
	}
}

// TestHealthURLPreservesPrefixAndQuery verifies the helper independently:
// trailing slashes don't double up and query parameters survive.
func TestHealthURLPreservesPrefixAndQuery(t *testing.T) {
	cases := []struct {
		base, path, want string
	}{
		{"http://host:8000/model/proxy/55/", "v1/health", "http://host:8000/model/proxy/55/v1/health"},
		{"http://host:8000/model/proxy/55", "health", "http://host:8000/model/proxy/55/health"},
		{"http://host:8000", "v1/health", "http://host:8000/v1/health"},
		{"http://host:8000/prefix?token=abc", "health", "http://host:8000/prefix/health?token=abc"},
		// Encoded separators in a proxy prefix must stay encoded on the wire.
		{"http://host/proxy/a%2Fb/", "v1/health", "http://host/proxy/a%2Fb/v1/health"},
		{"http://host/proxy/a%2Fb/", "health", "http://host/proxy/a%2Fb/health"},
	}
	for _, c := range cases {
		u, err := url.Parse(c.base)
		if err != nil {
			t.Fatal(err)
		}
		if got := healthURL(u, c.path); got != c.want {
			t.Errorf("healthURL(%q, %q) = %q, want %q", c.base, c.path, got, c.want)
		}
	}
}

// TestMinerUAPIURLPreservesQuery verifies that API paths are appended before
// the query string, for both the local parse endpoint and the V1 probe URL.
func TestMinerUAPIURLPreservesQuery(t *testing.T) {
	cases := []struct {
		base, path, want string
	}{
		{"http://host/model/proxy/55?token=x", "file_parse", "http://host/model/proxy/55/file_parse?token=x"},
		{"http://host/model/proxy/55/?token=a/b/", "v1/health", "http://host/model/proxy/55/v1/health?token=a/b/"},
		{"http://host/proxy/a%2Fb/?token=x", "v1/tasks", "http://host/proxy/a%2Fb/v1/tasks?token=x"},
	}
	for _, c := range cases {
		got, err := minerUAPIURL(c.base, c.path)
		if err != nil {
			t.Fatalf("minerUAPIURL(%q, %q): %v", c.base, c.path, err)
		}
		if got != c.want {
			t.Errorf("minerUAPIURL(%q, %q) = %q, want %q", c.base, c.path, got, c.want)
		}
	}
}
