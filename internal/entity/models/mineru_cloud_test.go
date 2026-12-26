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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestIsMinerUCloudBase(t *testing.T) {
	if !IsMinerUCloudBase("https://mineru.net") {
		t.Fatal("mineru.net should be the cloud host")
	}
	if !IsMinerUCloudBase("https://mineru.net/api/v4") {
		t.Fatal("path on mineru.net should still be the cloud host")
	}
	if IsMinerUCloudBase("http://127.0.0.1:8000") {
		t.Fatal("local MinerU is not the cloud host")
	}
}

func TestMinerUCloudModelVersion(t *testing.T) {
	if got := minerUCloudModelVersion("pipeline"); got != "pipeline" {
		t.Fatalf("pipeline = %q", got)
	}
	if got := minerUCloudModelVersion("vlm-http-client"); got != "vlm" {
		t.Fatalf("vlm-http-client = %q", got)
	}
}

func TestParseMinerUCloudV4(t *testing.T) {
	orig := minerUV1PollInitial
	minerUV1PollInitial = time.Millisecond
	t.Cleanup(func() { minerUV1PollInitial = orig })

	zipBytes := minerUTestZip(t, "full.md", "# Cloud\n")
	var mu sync.Mutex
	var uploaded []byte
	var polls int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/file-urls/batch":
			if got := r.Header.Get("Authorization"); got != "Bearer secret" {
				t.Errorf("auth = %q", got)
			}
			var raw []byte
			raw, _ = io.ReadAll(r.Body)
			if !strings.Contains(string(raw), `"model_version":"vlm"`) {
				t.Errorf("body = %s", raw)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok","data":{"batch_id":"b1","file_urls":["`+server.URL+`/upload"]}}`)
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploaded = append([]byte(nil), body...)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/extract-results/batch/b1":
			mu.Lock()
			polls++
			n := polls
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"code":0,"data":{"extract_result":[{"state":"running"}]}}`))
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"extract_result":[{"state":"done","full_zip_url":"`+server.URL+`/zip"}]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/zip":
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	result, err := ParseMinerUCloud(context.Background(), server.URL, "secret", "doc.pdf", []byte("%PDF"), "vlm-http-client", "ocr", "ch")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Zip) == 0 || !strings.Contains(result.Markdown, "Cloud") {
		t.Fatalf("result zip=%d md=%q", len(result.Zip), result.Markdown)
	}
	mu.Lock()
	defer mu.Unlock()
	if string(uploaded) != "%PDF" {
		t.Fatalf("uploaded %q", uploaded)
	}
}

func TestParseMinerUCloudAgent(t *testing.T) {
	orig := minerUV1PollInitial
	minerUV1PollInitial = time.Millisecond
	t.Cleanup(func() { minerUV1PollInitial = orig })

	var polls int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent/parse/file":
			if r.Header.Get("Authorization") != "" {
				t.Errorf("agent API must not send Authorization, got %q", r.Header.Get("Authorization"))
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"task_id":"t1","file_url":"`+server.URL+`/upload"}}`)
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agent/parse/t1":
			polls++
			if polls == 1 {
				_, _ = w.Write([]byte(`{"code":0,"data":{"state":"running"}}`))
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"state":"done","markdown_url":"`+server.URL+`/full.md"}}`)
		case r.URL.Path == "/full.md":
			_, _ = w.Write([]byte("# Agent\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	result, err := ParseMinerUCloud(context.Background(), server.URL, "", "doc.pdf", []byte("%PDF"), "pipeline", "auto", "en")
	if err != nil {
		t.Fatal(err)
	}
	if result.Markdown != "# Agent\n" {
		t.Fatalf("markdown = %q", result.Markdown)
	}
}

func TestMinerUCloudReachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := minerUCloudReachable(context.Background(), server.Client(), u); err != nil {
		t.Fatal(err)
	}
}

func TestParseMinerUCloudRespectsContextDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		http.Error(w, "too late", http.StatusOK)
	}))
	defer server.Close()

	_, err := ParseMinerUCloud(ctx, server.URL, "secret", "doc.pdf", []byte("%PDF"), "vlm-http-client", "ocr", "ch")
	if err == nil {
		t.Fatal("expected deadline exceeded error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("expected context deadline exceeded, got: %v", err)
	}
}

// MinerU returns Chinese error bodies. The 300-byte cap must fall between
// characters so the error stays valid UTF-8.
func TestMinerUCloudErrorTextCutsOnCharacterBoundary(t *testing.T) {
	// "x" shifts the 3-byte characters so byte 300 lands inside one.
	got := minerUCloudErrorText([]byte("x" + strings.Repeat("错", 200)))
	if !utf8.ValidString(got) {
		t.Fatalf("error text is not valid UTF-8: ends in %q", got[len(got)-6:])
	}
	if len(got) > 300 {
		t.Fatalf("error text is %d bytes, want at most 300", len(got))
	}
	if want := "x" + strings.Repeat("错", 99); got != want {
		t.Fatalf("error text has %d characters, want 100", utf8.RuneCountInString(got))
	}

	if got := minerUCloudErrorText([]byte(strings.Repeat("a", 400))); got != strings.Repeat("a", 300) {
		t.Fatalf("ASCII cap changed: %d bytes", len(got))
	}
	if got := minerUCloudErrorText([]byte("<html><body>502</body></html>")); got != "HTML error page" {
		t.Fatalf("HTML bodies are no longer summarized: %q", got)
	}
}
