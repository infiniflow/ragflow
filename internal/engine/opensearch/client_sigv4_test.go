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

package opensearch

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"ragflow/internal/server/config"
)

func TestNewEngineAWSSigV4SignsRequests(t *testing.T) {
	stubAWSConfig(t, aws.Config{
		Region:      "us-east-2",
		Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", ""),
	}, nil)

	var mu sync.Mutex
	var authHeaders []string
	var contentSHAHeaders []string

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		contentSHAHeaders = append(contentSHAHeaders, r.Header.Get("X-Amz-Content-Sha256"))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			_, _ = w.Write([]byte(`{"version":{"distribution":"opensearch","number":"2.19.0"}}`))
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_index_template/"):
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_cat/indices/"):
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	caPath := filepath.Join(t.TempDir(), "ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatalf("write test CA: %v", err)
	}

	_, err := NewEngine(t.Context(), config.OpenSearchConfig{
		Hosts:      server.URL,
		Username:   "ignored-user",
		Password:   "ignored-password",
		AuthType:   "aws_sigv4",
		AWSRegion:  "us-east-2",
		CACertPath: caPath,
	})
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(authHeaders) == 0 {
		t.Fatal("NewEngine() made no requests")
	}
	for i, header := range authHeaders {
		if !strings.HasPrefix(header, "AWS4-HMAC-SHA256 ") {
			t.Fatalf("request %d Authorization = %q, want AWS4-HMAC-SHA256", i, header)
		}
		if strings.HasPrefix(header, "Basic ") {
			t.Fatalf("request %d must not use Basic auth: %q", i, header)
		}
		if !strings.Contains(header, "/us-east-2/es/aws4_request") {
			t.Fatalf("request %d credential scope = %q, want /us-east-2/es/aws4_request", i, header)
		}
		if strings.TrimSpace(contentSHAHeaders[i]) == "" {
			t.Fatalf("request %d is missing X-Amz-Content-Sha256", i)
		}
	}
}

func TestNewEngineAWSSigV4RejectsHTTP(t *testing.T) {
	stubAWSConfig(t, aws.Config{
		Region:      "us-east-2",
		Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", ""),
	}, nil)

	_, err := NewEngine(t.Context(), config.OpenSearchConfig{
		Hosts:     "http://os.example:9200",
		AuthType:  "aws_sigv4",
		AWSRegion: "us-east-2",
	})
	if err == nil || !strings.Contains(err.Error(), "requires https:// os.hosts") {
		t.Fatalf("NewEngine() error = %v, want https:// os.hosts error", err)
	}
}
