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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type webdavTestFile struct {
	content     string
	size        int64
	hasSize     bool
	modified    string
	isDir       bool
	headerDelay time.Duration
	bodyDelay   time.Duration
	// getRecorded receives one value after the handler records a GET for this
	// file, so a test whose client times out before the headers arrive can wait
	// for the request to be observed instead of racing the handler goroutine.
	getRecorded chan<- struct{}
}

// webdavTestLog records requests made by the fixture handler. A test may read
// it while a handler goroutine is still running (for example after a
// client-side header timeout), so every access goes through the mutex.
type webdavTestLog struct {
	mu    sync.Mutex
	items []string
}

func (l *webdavTestLog) add(value string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = append(l.items, value)
}

func (l *webdavTestLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.items...)
}

// newWebDAVTestServer serves a small static WebDAV tree.
func newWebDAVTestServer(t *testing.T, files map[string]webdavTestFile) (*httptest.Server, *webdavTestLog, *webdavTestLog) {
	t.Helper()
	return newWebDAVTestServerAtMount(t, "", files)
}

// newWebDAVMountedTestServer serves a small static WebDAV tree under a non-root endpoint path.
func newWebDAVMountedTestServer(t *testing.T, mountPath string, files map[string]webdavTestFile) (*httptest.Server, *webdavTestLog, *webdavTestLog) {
	t.Helper()
	return newWebDAVTestServerAtMount(t, mountPath, files)
}

func newWebDAVTestServerAtMount(t *testing.T, mountPath string, files map[string]webdavTestFile) (*httptest.Server, *webdavTestLog, *webdavTestLog) {
	t.Helper()
	withConnectorLoopbackTestHook(t)
	var authHeaders webdavTestLog
	var getRequests webdavTestLog
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "user" || password != "pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authHeaders.add(r.Header.Get("Authorization"))
		if mountPath != "" && !strings.HasPrefix(r.URL.Path, mountPath) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		apiPath := strings.TrimPrefix(r.URL.Path, mountPath)
		if apiPath == "" {
			apiPath = "/"
		}

		switch r.Method {
		case "PROPFIND":
			if _, ok := files[apiPath]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var body bytes.Buffer
			body.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
			body.WriteString(`<D:multistatus xmlns:D="DAV:">` + "\n")
			writeWebDAVTestResponse(&body, r.URL.Path, files[apiPath])
			for itemPath, item := range files {
				if itemPath != apiPath && webDAVTestParent(itemPath) == apiPath {
					href := itemPath
					if mountPath != "" {
						href = mountPath + itemPath
					}
					writeWebDAVTestResponse(&body, href, item)
				}
			}
			body.WriteString(`</D:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, body.String())
		case "GET":
			entry, ok := files[apiPath]
			if !ok || entry.isDir {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			getRequests.add(r.URL.Path)
			if entry.getRecorded != nil {
				select {
				case entry.getRecorded <- struct{}{}:
				default:
				}
			}
			if entry.headerDelay > 0 {
				time.Sleep(entry.headerDelay)
			}
			w.WriteHeader(http.StatusOK)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			if entry.bodyDelay > 0 {
				time.Sleep(entry.bodyDelay)
			}
			_, _ = io.WriteString(w, entry.content)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server, &authHeaders, &getRequests
}

func writeWebDAVTestResponse(body *bytes.Buffer, href string, file webdavTestFile) {
	body.WriteString(`<D:response><D:href>` + href + `</D:href><D:propstat><D:prop>`)
	if file.isDir {
		body.WriteString(`<D:resourcetype><D:collection/></D:resourcetype>`)
	}
	if file.hasSize {
		fmt.Fprintf(body, `<D:getcontentlength>%d</D:getcontentlength>`, file.size)
	}
	if file.modified != "" {
		body.WriteString(`<D:getlastmodified>` + file.modified + `</D:getlastmodified>`)
	}
	body.WriteString(`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
}

func webDAVTestParent(itemPath string) string {
	trimmed := strings.TrimRight(itemPath, "/")
	if trimmed == "" {
		return "/"
	}
	index := strings.LastIndex(trimmed, "/")
	if index < 0 {
		return "/"
	}
	return trimmed[:index+1]
}

func webDAVTestTree() map[string]webdavTestFile {
	return map[string]webdavTestFile{
		"/":                 {isDir: true},
		"/notes/":           {isDir: true},
		"/notes/alpha.txt":  {content: "hello alpha", size: 11, hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT"},
		"/notes/beta.md":    {content: "hello beta", size: 10, hasSize: true, modified: "Sat, 03 Jan 2026 00:00:00 GMT"},
		"/notes/big.bin":    {content: "bin", size: 3, hasSize: true, modified: "Thu, 01 Jan 2026 00:00:00 GMT"},
		"/notes/skip.png":   {content: "png", size: 3, hasSize: true, modified: "Thu, 01 Jan 2026 00:00:00 GMT"},
		"/notes/nosize.txt": {content: "x", hasSize: false, modified: "Thu, 01 Jan 2026 00:00:00 GMT"},
		"/notes/huge.txt":   {content: "huge", size: 21, hasSize: true, modified: "Thu, 01 Jan 2026 00:00:00 GMT"},
		"/docs/":            {isDir: true},
		"/docs/alpha.txt":   {content: "hello alpha docs", size: 15, hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT"},
		"/docs/gamma.pdf":   {content: "hello gamma", size: 11, hasSize: true, modified: "Tue, 06 Jan 2026 00:00:00 GMT"},
	}
}

func withWebDAVBodyIdleTimeout(t *testing.T, timeout time.Duration) {
	t.Helper()
	original := webdavBodyIdleTimeout
	webdavBodyIdleTimeout = timeout
	t.Cleanup(func() { webdavBodyIdleTimeout = original })
}

func TestWebDAVDownloadCutsOffAStalledBody(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	withWebDAVBodyIdleTimeout(t, 100*time.Millisecond)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(400 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}))
	defer server.Close()
	client := &webdavClient{baseURL: server.URL, httpClient: &http.Client{}}

	if _, err := client.download(context.Background(), server.URL+"/file", 1024); err == nil {
		t.Fatal("download succeeded despite a body that stopped arriving past the idle timeout")
	}
}

func TestWebDAVDownloadKeepsAProgressingBodyAlive(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	withWebDAVBodyIdleTimeout(t, 300*time.Millisecond)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 5; i++ {
			_, _ = io.WriteString(w, "ab")
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(100 * time.Millisecond)
		}
	}))
	defer server.Close()
	client := &webdavClient{baseURL: server.URL, httpClient: &http.Client{}}

	blob, err := client.download(context.Background(), server.URL+"/file", 1024)
	if err != nil {
		t.Fatalf("download failed on a progressing body: %v", err)
	}
	if string(blob) != "ababababab" {
		t.Fatalf("blob = %q, want %q", string(blob), "ababababab")
	}
}

func withWebDAVDownloadBudget(t *testing.T, floor time.Duration, minRate int64) {
	t.Helper()
	originalFloor, originalRate := webdavDownloadFloorTimeout, webdavDownloadMinRate
	webdavDownloadFloorTimeout, webdavDownloadMinRate = floor, minRate
	t.Cleanup(func() {
		webdavDownloadFloorTimeout, webdavDownloadMinRate = originalFloor, originalRate
	})
}

func TestWebDAVDownloadCutsOffAProgressingBodyPastItsTotalBudget(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	// A tiny body at 1 MiB/s adds about a millisecond to the 80ms floor, so
	// the trickle below stays well under the idle timeout but outlasts the
	// total budget.
	withWebDAVDownloadBudget(t, 80*time.Millisecond, 1<<20)
	withWebDAVBodyIdleTimeout(t, time.Second)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 60; i++ {
			_, _ = io.WriteString(w, "ab")
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(15 * time.Millisecond):
			}
		}
	}))
	defer server.Close()
	client := &webdavClient{baseURL: server.URL, httpClient: &http.Client{}}

	if _, err := client.download(context.Background(), server.URL+"/file", 1024); err == nil {
		t.Fatal("download succeeded despite a progressing body that outlasted its total budget")
	}
}

func TestWebDAVDownloadBudgetScalesWithAllowedSize(t *testing.T) {
	if got := webdavDownloadBudget(defaultWebDAVSizeThreshold); got < 5*time.Minute {
		t.Fatalf("default budget = %s, want at least 5m so a slow allowed file can finish", got)
	}
	if small, large := webdavDownloadBudget(defaultWebDAVSizeThreshold), webdavDownloadBudget(2*defaultWebDAVSizeThreshold); large <= small {
		t.Fatalf("budget did not grow with the allowed size: %s vs %s", small, large)
	}
	if got := webdavDownloadBudget(math.MaxInt64); got != webdavMaxDownloadBudget {
		t.Fatalf("unbounded limit budget = %s, want the %s cap", got, webdavMaxDownloadBudget)
	}
}

func TestWebDAVDownloadReadsWhenTheLimitIsMaxInt64(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "payload")
	}))
	defer server.Close()
	client := &webdavClient{baseURL: server.URL, httpClient: &http.Client{}}

	blob, err := client.download(context.Background(), server.URL+"/file", math.MaxInt64)
	if err != nil {
		t.Fatalf("download failed with an unbounded limit: %v", err)
	}
	if string(blob) != "payload" {
		t.Fatalf("blob = %q, want %q", string(blob), "payload")
	}
}

func withWebDAVDownloadHeaderTimeout(t *testing.T, timeout time.Duration) {
	t.Helper()
	original := webdavDownloadHeaderTimeout
	webdavDownloadHeaderTimeout = timeout
	t.Cleanup(func() { webdavDownloadHeaderTimeout = original })
}

func TestWebDAVConnectorOpenSyncWaitsForSlowDownloadBody(t *testing.T) {
	withWebDAVDownloadHeaderTimeout(t, 100*time.Millisecond)
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "1024")
	server, _, _ := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":               {isDir: true},
		"/notes/":         {isDir: true},
		"/notes/slow.txt": {content: "slow body", size: 9, hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT", bodyDelay: 300 * time.Millisecond},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("batch len = %d, want 1", len(batch.Documents))
	}
	blob, err := session.(Fetcher).Fetch(context.Background(), *batch.Documents[0].FetchRef)
	if err != nil {
		t.Fatalf("Fetch failed on a body that arrives after the header budget: %v", err)
	}
	if string(blob) != "slow body" {
		t.Fatalf("blob = %q, want %q", string(blob), "slow body")
	}
}

func TestWebDAVConnectorOpenSyncBoundsDownloadHeaderWait(t *testing.T) {
	withWebDAVDownloadHeaderTimeout(t, 100*time.Millisecond)
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "1024")
	getRecorded := make(chan struct{}, 1)
	server, _, getRequests := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":                {isDir: true},
		"/notes/":          {isDir: true},
		"/notes/stuck.txt": {content: "stuck", size: 5, hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT", headerDelay: 300 * time.Millisecond, getRecorded: getRecorded},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("batch len = %d, want 1", len(batch.Documents))
	}
	if _, err := session.(Fetcher).Fetch(context.Background(), *batch.Documents[0].FetchRef); err == nil {
		t.Fatal("Fetch succeeded despite response headers arriving past the header budget")
	}
	select {
	case <-getRecorded:
	case <-time.After(5 * time.Second):
		t.Fatal("download request never reached the server")
	}
	if got := getRequests.snapshot(); len(got) != 1 {
		t.Fatalf("download requests = %d, want 1", len(got))
	}
}

func webDAVTestConnector(t *testing.T, serverURL string, allowImages bool, batchSize int) *WebDAVConnector {
	t.Helper()
	config := map[string]any{
		"base_url":     serverURL,
		"remote_path":  "/",
		"batch_size":   batchSize,
		"allow_images": allowImages,
		"credentials": map[string]any{
			"username": "user",
			"password": "pass",
		},
	}
	connector, err := NewWebDAVConnector(config)
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	return connector
}

func TestNewWebDAVConnectorPreservesDefaultHTTPTransport(t *testing.T) {
	connector, err := NewWebDAVConnector(map[string]any{})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	if connector.client.httpClient.Transport != nil {
		t.Fatalf("HTTP transport = %T, want nil default transport", connector.client.httpClient.Transport)
	}
}

func TestNewWebDAVConnectorUsesCustomCACertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	caCertPath := filepath.Join(t.TempDir(), "webdav-ca.pem")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caCertPath, caPEM, 0o600); err != nil {
		t.Fatalf("write CA certificate: %v", err)
	}

	connector, err := NewWebDAVConnector(map[string]any{
		"base_url":     server.URL,
		"ca_cert_path": caCertPath,
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), webdavRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	resp, err := connector.client.httpClient.Do(req)
	if err != nil {
		t.Fatalf("request with custom CA failed: %v", err)
	}
	defer resp.Body.Close()
}

func TestNewWebDAVConnectorRejectsInvalidCACertificate(t *testing.T) {
	tests := []struct {
		name       string
		caCertPath func(t *testing.T) string
	}{
		{
			name: "missing file",
			caCertPath: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing.pem")
			},
		},
		{
			name: "invalid PEM",
			caCertPath: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "invalid.pem")
				if err := os.WriteFile(path, []byte("not a certificate"), 0o600); err != nil {
					t.Fatalf("write invalid CA certificate: %v", err)
				}
				return path
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewWebDAVConnector(map[string]any{"ca_cert_path": tt.caCertPath(t)})
			var validationErr *ConnectorValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("error = %v, want ConnectorValidationError", err)
			}
		})
	}
}

func TestWebDAVConnectorValidate(t *testing.T) {
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())

	connector := webDAVTestConnector(t, server.URL, false, 2)
	if err := connector.Validate(context.Background()); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	missingCredentials, err := NewWebDAVConnector(map[string]any{
		"base_url":    server.URL,
		"credentials": map[string]any{},
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	if err := missingCredentials.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "username and password") {
		t.Fatalf("missing credentials error = %v", err)
	}

	badPassword, err := NewWebDAVConnector(map[string]any{
		"base_url": server.URL,
		"credentials": map[string]any{
			"username": "user",
			"password": "wrong",
		},
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	if err := badPassword.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "credentials appear invalid") {
		t.Fatalf("bad password error = %v", err)
	}

	missingPath, err := NewWebDAVConnector(map[string]any{
		"base_url":    server.URL,
		"remote_path": "/missing",
		"credentials": map[string]any{
			"username": "user",
			"password": "pass",
		},
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	if err := missingPath.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing path error = %v", err)
	}
}

func TestWebDAVConnectorValidateConnectorSetting(t *testing.T) {
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())

	connector := webDAVTestConnector(t, server.URL, false, 2)
	if err := connector.ValidateConnectorSetting(t.Context(), nil); err != nil {
		t.Fatalf("ValidateConnectorSetting failed: %v", err)
	}

	missingCredentials, err := NewWebDAVConnector(map[string]any{
		"base_url":    server.URL,
		"credentials": map[string]any{},
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}
	err = missingCredentials.ValidateConnectorSetting(t.Context(), nil)
	if err == nil || !strings.Contains(err.Error(), "username and password") {
		t.Fatalf("missing credentials error = %v", err)
	}
}

func TestWebDAVConnectorOpenSyncFull(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, authHeaders, _ := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 2)

	session, err := connector.OpenSync(t.Context(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     mustTime(t, "2026-01-07T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()

	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch first failed: %v", err)
	}
	if len(first.Documents) != 2 {
		t.Fatalf("first batch len = %d, want 2: %+v", len(first.Documents), first.Documents)
	}
	alphaDocs := first.Documents[0]
	if alphaDocs.SourceID != "webdav:"+server.URL+":"+server.URL+"/docs/alpha.txt" {
		t.Fatalf("docs alpha source id = %s", alphaDocs.SourceID)
	}
	if alphaDocs.SemanticIdentifier != "docs / alpha.txt" {
		t.Fatalf("docs alpha semantic identifier = %q", alphaDocs.SemanticIdentifier)
	}
	if alphaDocs.Extension != ".txt" {
		t.Fatalf("docs alpha extension = %q", alphaDocs.Extension)
	}
	if alphaDocs.FetchRef == nil || alphaDocs.FetchRef.Key != server.URL+"/docs/alpha.txt" || alphaDocs.FetchRef.SizeHint != 15 {
		t.Fatalf("docs alpha fetch ref = %+v", alphaDocs.FetchRef)
	}
	if alphaDocs.SizeBytes != 15 {
		t.Fatalf("docs alpha size = %d", alphaDocs.SizeBytes)
	}
	if alphaDocs.Blob != nil {
		t.Fatalf("docs alpha blob = %q, want lazy fetch", alphaDocs.Blob)
	}
	alphaBlob, err := session.(Fetcher).Fetch(context.Background(), *alphaDocs.FetchRef)
	if err != nil {
		t.Fatalf("docs alpha fetch failed: %v", err)
	}
	if string(alphaBlob) != "hello alpha docs" {
		t.Fatalf("docs alpha blob = %q", alphaBlob)
	}
	if !alphaDocs.UpdatedAt.Equal(mustTime(t, "2026-01-02T00:00:00Z")) {
		t.Fatalf("docs alpha updated at = %v", alphaDocs.UpdatedAt)
	}
	if alphaDocs.Fingerprint == "" {
		t.Fatalf("docs alpha fingerprint is empty")
	}
	if first.Checkpoint == nil || first.Checkpoint.SourceID != "webdav:"+server.URL+":"+server.URL+"/docs/gamma.pdf" {
		t.Fatalf("first checkpoint = %+v", first.Checkpoint)
	}

	second, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch second failed: %v", err)
	}
	if len(second.Documents) != 2 {
		t.Fatalf("second batch len = %d, want 2", len(second.Documents))
	}
	notesAlpha := second.Documents[0]
	if notesAlpha.SourceID != "webdav:"+server.URL+":"+server.URL+"/notes/alpha.txt" {
		t.Fatalf("notes alpha source id = %s", notesAlpha.SourceID)
	}
	if notesAlpha.SemanticIdentifier != "notes / alpha.txt" {
		t.Fatalf("notes alpha semantic identifier = %q", notesAlpha.SemanticIdentifier)
	}
	if second.Documents[1].FetchRef == nil || second.Documents[1].FetchRef.Key != server.URL+"/notes/beta.md" {
		t.Fatalf("beta fetch ref = %+v", second.Documents[1].FetchRef)
	}
	betaBlob, err := session.(Fetcher).Fetch(context.Background(), *second.Documents[1].FetchRef)
	if err != nil {
		t.Fatalf("beta fetch failed: %v", err)
	}
	if string(betaBlob) != "hello beta" {
		t.Fatalf("beta blob = %q", betaBlob)
	}

	if _, err := session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("NextBatch EOF = %v", err)
	}

	expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:pass"))
	if got := authHeaders.snapshot(); len(got) == 0 || got[0] != expectedAuth {
		t.Fatalf("auth headers = %v, want %s", got, expectedAuth)
	}
}

// TestWebDAVConnectorOpenSyncSelectsRetrySourcesOutsideTheWindow verifies a
// document the previous run failed to fetch is re-selected by source id even
// after its modified time has left the window. Without the seed the file stays
// below the lower bound forever, which is what lets the runner advance the
// completion watermark instead of pinning it to the failure.
func TestWebDAVConnectorOpenSyncSelectsRetrySourcesOutsideTheWindow(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 10)

	start := mustTime(t, "2026-01-05T00:00:00Z")
	request := SyncRequest{WindowStart: &start, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")}
	session, err := connector.OpenSync(t.Context(), request)
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	_ = session.Close()
	if len(batch.Documents) != 1 || batch.Documents[0].SemanticIdentifier != "gamma.pdf" {
		t.Fatalf("unseeded batch = %+v, want only the in-window document", batch.Documents)
	}

	request.RetrySources = []RetrySource{{
		SourceID:  connector.sourceID(server.URL + "/docs/alpha.txt"),
		Failures:  1,
		UpdatedAt: mustTime(t, "2026-01-02T00:00:00Z"),
	}}
	session, err = connector.OpenSync(t.Context(), request)
	if err != nil {
		t.Fatalf("OpenSync with retry sources failed: %v", err)
	}
	batch, err = session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	_ = session.Close()
	want := []string{"docs / alpha.txt", "gamma.pdf"}
	if len(batch.Documents) != len(want) {
		t.Fatalf("seeded batch len = %d, want %d: %+v", len(batch.Documents), len(want), batch.Documents)
	}
	for i, identifier := range want {
		if batch.Documents[i].SemanticIdentifier != identifier {
			t.Fatalf("seeded document[%d] = %q, want %q", i, batch.Documents[i].SemanticIdentifier, identifier)
		}
	}
}

func TestWebDAVConnectorOpenSyncIncremental(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 10)

	start := mustTime(t, "2026-01-02T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()

	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	// The lower bound reaches a day below the watermark, so files stamped
	// exactly at the watermark are rechecked; nothing older than the tolerance
	// and nothing past the window end may appear.
	want := []string{"docs / alpha.txt", "notes / alpha.txt", "beta.md"}
	if len(batch.Documents) != len(want) {
		t.Fatalf("incremental batch len = %d, want %d: %+v", len(batch.Documents), len(want), batch.Documents)
	}
	for i, identifier := range want {
		if batch.Documents[i].SemanticIdentifier != identifier {
			t.Fatalf("incremental document[%d] = %q, want %q", i, batch.Documents[i].SemanticIdentifier, identifier)
		}
	}
}

func TestWebDAVConnectorOpenSyncExcludesFilesOlderThanMtimeTolerance(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":          {isDir: true},
		"/old.txt":   {content: "old", size: 3, hasSize: true, modified: "Tue, 30 Dec 2025 00:00:00 GMT"},
		"/edge.txt":  {content: "edge", size: 4, hasSize: true, modified: "Thu, 01 Jan 2026 00:00:00 GMT"},
		"/near.txt":  {content: "near", size: 4, hasSize: true, modified: "Thu, 01 Jan 2026 12:00:00 GMT"},
		"/fresh.txt": {content: "fresh", size: 5, hasSize: true, modified: "Fri, 02 Jan 2026 06:00:00 GMT"},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)

	start := mustTime(t, "2026-01-02T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()

	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 3 {
		t.Fatalf("batch len = %d, want 3: %+v", len(batch.Documents), batch.Documents)
	}
	// edge.txt sits exactly on the widened lower bound (watermark minus the
	// tolerance), which the bound includes; old.txt sits below it.
	want := []string{"edge.txt", "fresh.txt", "near.txt"}
	for i, identifier := range want {
		if batch.Documents[i].SemanticIdentifier != identifier {
			t.Fatalf("documents[%d] = %q, want %q", i, batch.Documents[i].SemanticIdentifier, identifier)
		}
	}
}

// TestWebDAVConnectorOpenSyncFingerprintsWithoutDownloading pins the contract
// SyncRunner relies on: a selected document carries a fingerprint from the
// listing, so an unchanged poll costs no GET.
func TestWebDAVConnectorOpenSyncFingerprintsWithoutDownloading(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, getRequests := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":           {isDir: true},
		"/band.txt":   {content: "band body", size: 9, hasSize: true, modified: "Sat, 03 Jan 2026 12:00:00 GMT"},
		"/stable.txt": {content: "stable body", size: 11, hasSize: true, modified: "Fri, 02 Jan 2026 06:00:00 GMT"},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)

	// Both mtimes sit below the watermark, the shape a lagging server clock
	// produces, and inside the day of tolerance the connector rechecks.
	start := mustTime(t, "2026-01-03T00:00:00Z")
	request := SyncRequest{WindowStart: &start, WindowEnd: mustTime(t, "2026-01-04T00:00:00Z")}
	collect := func() map[string]string {
		t.Helper()
		session, err := connector.OpenSync(t.Context(), request)
		if err != nil {
			t.Fatalf("OpenSync failed: %v", err)
		}
		defer session.Close()
		fingerprints := map[string]string{}
		for {
			batch, batchErr := session.NextBatch(context.Background())
			if errors.Is(batchErr, io.EOF) {
				return fingerprints
			}
			if batchErr != nil {
				t.Fatalf("NextBatch failed: %v", batchErr)
			}
			for _, doc := range batch.Documents {
				if doc.Blob != nil {
					t.Fatalf("%s was downloaded during OpenSync", doc.SourceID)
				}
				if doc.FetchRef == nil {
					t.Fatalf("%s has no fetch reference", doc.SourceID)
				}
				if doc.Fingerprint == "" {
					t.Fatalf("%s has no fingerprint", doc.SourceID)
				}
				fingerprints[doc.SemanticIdentifier] = doc.Fingerprint
			}
		}
	}

	first := collect()
	if len(first) != 2 || first["band.txt"] == "" || first["stable.txt"] == "" {
		t.Fatalf("fingerprints = %v, want band.txt and stable.txt", first)
	}
	if got := getRequests.snapshot(); len(got) != 0 {
		t.Fatalf("download requests = %v, want none", got)
	}
	second := collect()
	for name, fingerprint := range first {
		if second[name] != fingerprint {
			t.Fatalf("%s fingerprint = %q, want stable %q", name, second[name], fingerprint)
		}
	}
}

func TestWebDAVConnectorMountedUnderNonRootPath(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, getRequests := newWebDAVMountedTestServer(t, "/webdav", webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL+"/webdav", false, 10)

	resolved, err := connector.client.resolve("/notes")
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	if resolved != server.URL+"/webdav/notes" {
		t.Fatalf("resolved URL = %q, want %q", resolved, server.URL+"/webdav/notes")
	}

	if err := connector.Validate(context.Background()); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 4 {
		t.Fatalf("batch len = %d, want 4: %+v", len(batch.Documents), batch.Documents)
	}
	mountedSourceID := "webdav:" + server.URL + "/webdav:" + server.URL + "/webdav/notes/alpha.txt"
	foundMountedSourceID := false
	for _, doc := range batch.Documents {
		if doc.SourceID == mountedSourceID {
			foundMountedSourceID = true
		}
		if !strings.HasPrefix(doc.SourceID, "webdav:"+server.URL+"/webdav:") {
			t.Fatalf("source id escaped mount path: %q", doc.SourceID)
		}
	}
	if !foundMountedSourceID {
		t.Fatalf("missing mounted source id %q in %+v", mountedSourceID, batch.Documents)
	}
	if got := getRequests.snapshot(); len(got) != 0 {
		t.Fatalf("download requests during OpenSync = %v, want none", got)
	}
	for _, doc := range batch.Documents {
		if _, err := session.(Fetcher).Fetch(context.Background(), *doc.FetchRef); err != nil {
			t.Fatalf("fetch %s failed: %v", doc.SourceID, err)
		}
	}
	if got := getRequests.snapshot(); len(got) != 4 {
		t.Fatalf("download requests = %d, want 4: %v", len(got), got)
	} else {
		for _, requestPath := range got {
			if !strings.HasPrefix(requestPath, "/webdav/") {
				t.Fatalf("download request escaped mount path: %q", requestPath)
			}
		}
	}
	if _, err := session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("NextBatch EOF = %v", err)
	}
}

func TestWebDAVConnectorOpenSyncIncludesSizedFileWithoutLastModified(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":                {isDir: true},
		"/notes/":          {isDir: true},
		"/notes/nomod.txt": {content: "no modified", size: 12, hasSize: true},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)

	windowEnd := mustTime(t, "2026-01-02T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: windowEnd})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("batch len = %d, want 1: %+v", len(batch.Documents), batch.Documents)
	}
	if !batch.Documents[0].UpdatedAt.Equal(windowEnd) {
		t.Fatalf("updated at = %v, want %v", batch.Documents[0].UpdatedAt, windowEnd)
	}

	unsetSession, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync with unset WindowEnd failed: %v", err)
	}
	defer unsetSession.Close()
	unsetBatch, err := unsetSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch with unset WindowEnd failed: %v", err)
	}
	if len(unsetBatch.Documents) != 1 {
		t.Fatalf("unset window batch len = %d, want 1: %+v", len(unsetBatch.Documents), unsetBatch.Documents)
	}
	if batch.Documents[0].SourceID != unsetBatch.Documents[0].SourceID {
		t.Fatalf("unset window source id = %q", unsetBatch.Documents[0].SourceID)
	}
	if unsetBatch.Documents[0].Fingerprint != "" {
		t.Fatalf("fingerprint without Last-Modified = %q, want empty so every poll refetches", unsetBatch.Documents[0].Fingerprint)
	}
	nomodBlob, err := unsetSession.(Fetcher).Fetch(context.Background(), *unsetBatch.Documents[0].FetchRef)
	if err != nil {
		t.Fatalf("unset window fetch failed: %v", err)
	}
	if string(nomodBlob) != "no modified" {
		t.Fatalf("unset window blob = %q", nomodBlob)
	}
	if unsetBatch.Documents[0].UpdatedAt.IsZero() {
		t.Fatalf("unset window updated at is zero")
	}
}

// TestWebDAVConnectorOpenSyncDownloadsAboveTheListResponseCap verifies a size
// threshold above the PROPFIND response bound still lists and fetches a file in
// between: the listing bound must follow the configured threshold, not the
// multistatus read cap, or the download bound would never see such a file. The
// same file stays in the prune retain set.
func TestWebDAVConnectorOpenSyncDownloadsAboveTheListResponseCap(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", fmt.Sprintf("%d", maxWebDAVResponseSize+1))
	content := strings.Repeat("x", maxWebDAVResponseSize+1)
	server, _, getRequests := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":                {isDir: true},
		"/notes/":          {isDir: true},
		"/notes/large.txt": {content: content, size: int64(len(content)), hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT"},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)
	if connector.sizeThreshold != maxWebDAVResponseSize+1 {
		t.Fatalf("threshold = %d, want the configured %d", connector.sizeThreshold, maxWebDAVResponseSize+1)
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("batch len = %d, want 1: %+v", len(batch.Documents), batch.Documents)
	}
	blob, err := session.(Fetcher).Fetch(context.Background(), *batch.Documents[0].FetchRef)
	if err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}
	if len(blob) != len(content) {
		t.Fatalf("fetched %d bytes, want %d", len(blob), len(content))
	}
	if got := getRequests.snapshot(); len(got) != 1 {
		t.Fatalf("download requests = %d, want 1", len(got))
	}

	pruneSession, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	defer pruneSession.Close()
	pruneBatch, err := pruneSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("prune NextBatch failed: %v", err)
	}
	if len(pruneBatch.Documents) != 1 {
		t.Fatalf("prune documents = %d, want 1 (the listed file must be retained)", len(pruneBatch.Documents))
	}
}

// TestWebDAVConnectorFetchReportsAnOversizedBodyAsIneligible verifies a body
// above the download cap is reported as permanently ineligible, so the runner
// does not hold the watermark behind a file it can never store. The listing
// declares a small size, which is how a server that reports a stale size
// reaches this path at all.
func TestWebDAVConnectorFetchReportsAnOversizedBodyAsIneligible(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", fmt.Sprintf("%d", maxWebDAVResponseSize))
	content := strings.Repeat("x", maxWebDAVResponseSize+1)
	server, _, getRequests := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":                {isDir: true},
		"/notes/":          {isDir: true},
		"/notes/large.txt": {content: content, size: 16, hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT"},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("batch len = %d, want 1: %+v", len(batch.Documents), batch.Documents)
	}
	_, err = session.(Fetcher).Fetch(context.Background(), *batch.Documents[0].FetchRef)
	if !errors.Is(err, ErrDocumentIneligible) {
		t.Fatalf("fetch oversized = %v, want ErrDocumentIneligible", err)
	}
	if !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("fetch error dropped the size cause: %v", err)
	}
	if got := getRequests.snapshot(); len(got) != 1 {
		t.Fatalf("download requests = %d, want 1", len(got))
	}
}

func TestWebDAVConnectorOpenSyncResumesAfterCheckpoint(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 2)

	windowEnd := mustTime(t, "2026-01-07T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: windowEnd})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch first failed: %v", err)
	}
	if first.Checkpoint == nil {
		t.Fatalf("first checkpoint is nil")
	}
	session.Close()

	resumed, err := connector.OpenSync(t.Context(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     windowEnd,
		Resume:        first.Checkpoint,
	})
	if err != nil {
		t.Fatalf("resume OpenSync failed: %v", err)
	}
	defer resumed.Close()
	second, err := resumed.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("resume NextBatch failed: %v", err)
	}
	if len(second.Documents) != 2 || second.Documents[0].SemanticIdentifier != "notes / alpha.txt" {
		t.Fatalf("resume documents = %+v", second.Documents)
	}
	if second.Checkpoint == nil || second.Checkpoint.SourceID != "webdav:"+server.URL+":"+server.URL+"/notes/beta.md" {
		t.Fatalf("resume checkpoint = %+v", second.Checkpoint)
	}
	if _, err := resumed.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("resume EOF = %v", err)
	}
}

// TestWebDAVConnectorOpenSyncResumeKeepsRetryBeforeCheckpoint verifies a retry
// source sorting at or before the saved anchor is still visited: another run
// can attach the retry set to a task whose checkpoint already passed it, and
// dropping it would complete with an empty retry set while the file stays
// unfetched.
func TestWebDAVConnectorOpenSyncResumeKeepsRetryBeforeCheckpoint(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 10)

	anchor := connector.sourceID(server.URL + "/docs/gamma.pdf")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     mustTime(t, "2026-01-07T00:00:00Z"),
		Resume:        &SyncCheckpoint{SourceID: anchor, Cursor: anchor},
		RetrySources: []RetrySource{{
			SourceID:  connector.sourceID(server.URL + "/docs/alpha.txt"),
			Failures:  1,
			UpdatedAt: mustTime(t, "2026-01-02T00:00:00Z"),
		}},
	})
	if err != nil {
		t.Fatalf("resume OpenSync failed: %v", err)
	}
	defer session.Close()

	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("resume NextBatch failed: %v", err)
	}
	want := []string{"docs / alpha.txt", "notes / alpha.txt", "beta.md"}
	if len(batch.Documents) != len(want) {
		t.Fatalf("resume documents = %+v, want %v", batch.Documents, want)
	}
	for i, identifier := range want {
		if batch.Documents[i].SemanticIdentifier != identifier {
			t.Fatalf("resume document[%d] = %q, want %q", i, batch.Documents[i].SemanticIdentifier, identifier)
		}
	}
}

func TestWebDAVConnectorOpenSyncResumeRejectsMissingCheckpoint(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 2)

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{}})
	if session != nil || err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume OpenSync = session %v, err %v, want ErrSyncResumeInvalid", session, err)
	}
}

func TestWebDAVConnectorOpenPrune(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, getRequests := newWebDAVTestServer(t, webDAVTestTree())
	connector := webDAVTestConnector(t, server.URL, false, 10)

	session, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	// The retain set answers whether the source still exists, so the oversized
	// huge.txt and the sizeless nosize.txt stay in it even though sync skips
	// them under this threshold; only files of unaccepted types are left out.
	if len(batch.Documents) != 6 {
		t.Fatalf("prune batch len = %d, want 6: %+v", len(batch.Documents), batch.Documents)
	}
	if batch.Documents[0].SourceID != "webdav:"+server.URL+":"+server.URL+"/docs/alpha.txt" ||
		batch.Documents[3].SourceID != "webdav:"+server.URL+":"+server.URL+"/notes/beta.md" ||
		batch.Documents[5].SourceID != "webdav:"+server.URL+":"+server.URL+"/notes/nosize.txt" {
		t.Fatalf("unexpected prune ids: %+v", batch.Documents)
	}
	if got := getRequests.snapshot(); len(got) != 0 {
		t.Fatalf("prune must not download files, got GETs: %v", got)
	}
	if _, err := session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("prune EOF = %v", err)
	}
}

// TestWebDAVConnectorOpenPruneRetainsAFileAboveTheDownloadThreshold verifies
// prune reports a source file even when the current threshold excludes it from
// sync: a document imported under a higher threshold must not be deleted by
// DeleteStale after the threshold is lowered while its source is still there.
func TestWebDAVConnectorOpenPruneRetainsAFileAboveTheDownloadThreshold(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "10")
	server, _, _ := newWebDAVTestServer(t, map[string]webdavTestFile{
		"/":                {isDir: true},
		"/notes/":          {isDir: true},
		"/notes/large.txt": {content: "0123456789abcdefghij", size: 20, hasSize: true, modified: "Fri, 02 Jan 2026 00:00:00 GMT"},
	})
	connector := webDAVTestConnector(t, server.URL, false, 10)
	want := connector.sourceID(server.URL + "/notes/large.txt")

	syncSession, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer syncSession.Close()
	if _, err := syncSession.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("OpenSync listed a file above the threshold: %v", err)
	}

	pruneSession, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	defer pruneSession.Close()
	pruneBatch, err := pruneSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("OpenPrune NextBatch failed: %v", err)
	}
	if len(pruneBatch.Documents) != 1 || pruneBatch.Documents[0].SourceID != want {
		t.Fatalf("prune documents = %+v, want [%s]", pruneBatch.Documents, want)
	}
}

func TestWebDAVConnectorFiltersAndImages(t *testing.T) {
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")
	server, _, _ := newWebDAVTestServer(t, webDAVTestTree())

	withoutImages := webDAVTestConnector(t, server.URL, false, 10)
	session, err := withoutImages.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	for _, doc := range batch.Documents {
		if strings.Contains(doc.SourceID, "skip.png") || strings.Contains(doc.SourceID, "huge.txt") ||
			strings.Contains(doc.SourceID, "nosize.txt") || strings.Contains(doc.SourceID, "big.bin") {
			t.Fatalf("filtered document leaked into batch: %s", doc.SourceID)
		}
	}

	withImages := webDAVTestConnector(t, server.URL, true, 10)
	imageSession, err := withImages.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync with images failed: %v", err)
	}
	defer imageSession.Close()
	imageBatch, err := imageSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch with images failed: %v", err)
	}
	if len(imageBatch.Documents) != 5 {
		t.Fatalf("with images batch len = %d, want 5", len(imageBatch.Documents))
	}
}

// TestWebDAVConnectorOpenSyncRejectsExternalHref verifies that PROPFIND responses
// containing absolute or protocol-relative hrefs to a different origin are rejected
// at URL resolution time, preventing any GET to the external host.
func TestWebDAVConnectorOpenSyncRejectsExternalHref(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	t.Setenv("BLOB_STORAGE_SIZE_THRESHOLD", "20")

	var externalRequests int
	externalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalRequests++
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(externalServer.Close)
	externalHost := strings.TrimPrefix(externalServer.URL, "http://")

	var getPaths []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			getPaths = append(getPaths, r.URL.Path)
			_, _ = io.WriteString(w, "hello")
			return
		}
		if r.Method != "PROPFIND" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
<D:response><D:href>/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/notes/alpha.txt</D:href><D:propstat><D:prop><D:getcontentlength>11</D:getcontentlength><D:getlastmodified>Fri, 02 Jan 2026 00:00:00 GMT</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>%s/secret.txt</D:href><D:propstat><D:prop><D:getcontentlength>5</D:getcontentlength><D:getlastmodified>Fri, 02 Jan 2026 00:00:00 GMT</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>//%s/secret.txt</D:href><D:propstat><D:prop><D:getcontentlength>5</D:getcontentlength><D:getlastmodified>Fri, 02 Jan 2026 00:00:00 GMT</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
</D:multistatus>`, externalServer.URL, externalHost))
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	// Build connector without auth so the test handler stays simple.
	connector, err := NewWebDAVConnector(map[string]any{
		"base_url":    server.URL,
		"remote_path": "/",
		"batch_size":  10,
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector failed: %v", err)
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	defer session.Close()

	for {
		batch, batchErr := session.NextBatch(context.Background())
		if errors.Is(batchErr, io.EOF) {
			break
		}
		if batchErr != nil {
			t.Fatalf("NextBatch failed: %v", batchErr)
		}
		for _, doc := range batch.Documents {
			if strings.Contains(doc.SourceID, externalHost) {
				t.Fatalf("external href leaked into sync results: %s", doc.SourceID)
			}
			if _, err := session.(Fetcher).Fetch(context.Background(), *doc.FetchRef); err != nil {
				t.Fatalf("fetch %s failed: %v", doc.SourceID, err)
			}
		}
	}

	if externalRequests != 0 {
		t.Fatalf("external server received %d request(s), want 0", externalRequests)
	}
	if len(getPaths) == 0 {
		t.Fatalf("expected GET for the legitimate file")
	}
}

// TestWebDAVSessionFetchSkipsUnreadableFile verifies a failed download is a
// per-document skip rather than a task failure, matching the pre-lazy
// behaviour that dropped the file and completed the run. An empty body is a
// different case: it is reported as permanently ineligible so it cannot hold
// the watermark.
func TestWebDAVSessionFetchSkipsUnreadableFile(t *testing.T) {
	session := &webdavSyncSession{download: func(context.Context, string) ([]byte, error) {
		return nil, fmt.Errorf("404 not found")
	}}
	_, err := session.Fetch(t.Context(), FetchReference{Key: "https://dav.example/a.txt"})
	if !errors.Is(err, ErrDocumentSkipped) {
		t.Fatalf("fetch error = %v, want ErrDocumentSkipped", err)
	}
	if errors.Is(err, ErrDocumentIneligible) {
		t.Fatalf("a status failure must stay retryable, got %v", err)
	}
	if !strings.Contains(err.Error(), "404 not found") {
		t.Fatalf("fetch error dropped the download cause: %v", err)
	}

	empty := &webdavSyncSession{download: func(context.Context, string) ([]byte, error) {
		return nil, nil
	}}
	if _, err := empty.Fetch(t.Context(), FetchReference{Key: "https://dav.example/empty.txt"}); !errors.Is(err, ErrDocumentIneligible) {
		t.Fatalf("empty body error = %v, want ErrDocumentIneligible", err)
	}
}

// TestWebDAVSessionBoundsConcurrentDownloads verifies one session never sends
// more simultaneous GETs than the per-server bound, so a catch-up sync cannot
// burst a server that previously served serial downloads.
func TestWebDAVSessionBoundsConcurrentDownloads(t *testing.T) {
	var inFlight, peak atomic.Int64
	release := make(chan struct{})
	session := &webdavSyncSession{download: func(ctx context.Context, _ string) ([]byte, error) {
		now := inFlight.Add(1)
		for {
			observed := peak.Load()
			if now <= observed || peak.CompareAndSwap(observed, now) {
				break
			}
		}
		<-release
		inFlight.Add(-1)
		return []byte("body"), nil
	}}

	const fetches = 12
	var wg sync.WaitGroup
	errs := make(chan error, fetches)
	for i := 0; i < fetches; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := session.Fetch(t.Context(), FetchReference{Key: "https://dav.example/a.txt"})
			errs <- err
		}()
	}
	// Let every goroutine reach the semaphore, then release them all.
	time.Sleep(100 * time.Millisecond)
	if got := inFlight.Load(); got > webdavMaxConcurrentDownloads {
		t.Fatalf("concurrent downloads = %d, want <= %d", got, webdavMaxConcurrentDownloads)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("fetch failed: %v", err)
		}
	}
	if got := peak.Load(); got > webdavMaxConcurrentDownloads {
		t.Fatalf("peak concurrent downloads = %d, want <= %d", got, webdavMaxConcurrentDownloads)
	}
	if peak.Load() == 0 {
		t.Fatalf("no download was observed")
	}
}
