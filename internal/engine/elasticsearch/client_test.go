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

package elasticsearch

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/server/config"
)

func TestBuildClientConfigAuthPrecedence(t *testing.T) {
	t.Run("api key overrides basic auth and trims whitespace", func(t *testing.T) {
		cfg := buildClientConfig(config.ElasticsearchConfig{
			Hosts:    "https://cloud.es.io:9243",
			Username: "elastic",
			Password: "default-password",
			APIKey:   "  dGVzdC1pZDp0ZXN0LWtleQ== \n",
		})
		if cfg.APIKey != "dGVzdC1pZDp0ZXN0LWtleQ==" {
			t.Fatalf("APIKey = %q, want %q", cfg.APIKey, "dGVzdC1pZDp0ZXN0LWtleQ==")
		}
		if cfg.Username != "" || cfg.Password != "" {
			t.Fatalf("expected basic auth credentials to be omitted when APIKey is set, got username=%q password=%q", cfg.Username, cfg.Password)
		}
	})

	t.Run("empty api key uses basic auth", func(t *testing.T) {
		cfg := buildClientConfig(config.ElasticsearchConfig{
			Hosts:    "http://localhost:1200",
			Username: "elastic",
			Password: "secret",
			APIKey:   "",
		})
		if cfg.APIKey != "" {
			t.Fatalf("APIKey = %q, want empty", cfg.APIKey)
		}
		if cfg.Username != "elastic" || cfg.Password != "secret" {
			t.Fatalf("got username=%q password=%q, want elastic/secret", cfg.Username, cfg.Password)
		}
	})

	t.Run("whitespace-only api key falls back to basic auth", func(t *testing.T) {
		cfg := buildClientConfig(config.ElasticsearchConfig{
			Hosts:    "http://localhost:1200",
			Username: "elastic",
			Password: "secret",
			APIKey:   "   \t\r\n  ",
		})
		if cfg.APIKey != "" {
			t.Fatalf("APIKey = %q, want empty", cfg.APIKey)
		}
		if cfg.Username != "elastic" || cfg.Password != "secret" {
			t.Fatalf("got username=%q password=%q, want elastic/secret", cfg.Username, cfg.Password)
		}
	})
}

func newFakeESServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu          sync.Mutex
		authHeaders []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()

		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			_, _ = w.Write([]byte(`{"name":"test-node","version":{"number":"8.11.3"}}`))
		case strings.HasPrefix(r.URL.Path, "/_index_template/"):
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case strings.HasPrefix(r.URL.Path, "/_cat/indices/"):
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		copied := make([]string, len(authHeaders))
		copy(copied, authHeaders)
		return copied
	}
}

func TestNewEngineUsesAPIKeyAuthHeader(t *testing.T) {
	srv, getAuthHeaders := newFakeESServer(t)

	const apiKey = "dGVzdC1pZDp0ZXN0LXNlY3JldA=="
	engine, err := NewEngine(context.Background(), config.ElasticsearchConfig{
		Hosts:    srv.URL,
		Username: "elastic",
		Password: "infini_rag_flow",
		APIKey:   "  " + apiKey + "  ",
	})
	if err != nil {
		t.Fatalf("NewEngine with API key failed: %v", err)
	}
	if err := engine.Ping(context.Background()); err != nil {
		t.Fatalf("Ping with API key failed: %v", err)
	}

	headers := getAuthHeaders()
	if len(headers) < 3 {
		t.Fatalf("expected at least 3 ES requests during NewEngine+Ping, got %d", len(headers))
	}
	for i, got := range headers {
		scheme, credential, ok := strings.Cut(got, " ")
		if !ok || !strings.EqualFold(scheme, "ApiKey") || credential != apiKey {
			t.Fatalf("request %d did not use the configured API key", i)
		}
	}
}

func TestNewEngineFallsBackToBasicAuthWithoutAPIKey(t *testing.T) {
	srv, getAuthHeaders := newFakeESServer(t)

	engine, err := NewEngine(context.Background(), config.ElasticsearchConfig{
		Hosts:    srv.URL,
		Username: "elastic",
		Password: "secret-password",
	})
	if err != nil {
		t.Fatalf("NewEngine with basic auth failed: %v", err)
	}
	if err := engine.Ping(context.Background()); err != nil {
		t.Fatalf("Ping with basic auth failed: %v", err)
	}

	headers := getAuthHeaders()
	if len(headers) < 3 {
		t.Fatalf("expected at least 3 ES requests during NewEngine+Ping, got %d", len(headers))
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("elastic:secret-password"))
	for i, got := range headers {
		if got != want {
			t.Fatalf("request %d Authorization = %q, want %q", i, got, want)
		}
	}
}

func TestNewEngineAPIKeyUnauthorizedErrorDoesNotLeakSecret(t *testing.T) {
	const secretAPIKey = "c3VwZXItc2VjcmV0LWFwaS1rZXktdmFsdWU="
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"root_cause":[{"type":"security_exception","reason":"unable to authenticate with provided credentials"}],"type":"security_exception","reason":"unable to authenticate with provided credentials"},"status":401}`))
	}))
	defer srv.Close()

	_, err := NewEngine(context.Background(), config.ElasticsearchConfig{
		Hosts:  srv.URL,
		APIKey: secretAPIKey,
	})
	if err == nil {
		t.Fatal("expected NewEngine to fail on 401 Unauthorized, got nil")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 status in error, got: %v", err)
	}
	if strings.Contains(err.Error(), secretAPIKey) {
		t.Fatalf("error leaked API key secret: %v", err)
	}
}
