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
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"strings"
	"testing"
	"time"
)

func TestHtmlToReadableMarkdown(t *testing.T) {
	out := htmlToReadableMarkdown([]byte("<p>hello</p><div>world</div>"))
	if bytes.Contains(out, []byte("<")) {
		t.Errorf("tags not stripped: %q", out)
	}
	if !bytes.Contains(out, []byte("hello")) || !bytes.Contains(out, []byte("world")) {
		t.Errorf("text lost: %q", out)
	}
}

func TestNormalizeUploadInfoContent_KeepsMarkupInNonHTMLFiles(t *testing.T) {
	cases := []struct {
		name, filename, contentType, body string
	}{
		{
			name:        "markdown with an html banner",
			filename:    "README.md",
			contentType: "text/markdown",
			body:        "<div align=\"center\">logo</div>\n\n```py\ndef f(a, b):\n    if a < b:\n        return a > 0\n```\n",
		},
		{
			name:        "markdown sent as octet-stream",
			filename:    "notes.md",
			contentType: "application/octet-stream",
			body:        "Use <div> for blocks and keep\n    indented code\n",
		},
		{
			name:        "email with an html part",
			filename:    "mail.eml",
			contentType: "message/rfc822",
			body:        "From: Alice <alice@example.com>\r\nSubject: hi\r\n\r\n<html><body>hi</body></html>\r\n",
		},
		{
			name:        "pdf whose stream contains a div",
			filename:    "report.pdf",
			contentType: "application/pdf",
			body:        "%PDF-1.4\n1 0 obj << /Type /Page >> endobj\n(<div>)\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, data := NormalizeUploadInfoContent(c.filename, c.contentType, []byte(c.body))
			if string(data) != c.body {
				t.Fatalf("content was rewritten:\n got %q\nwant %q", data, c.body)
			}
		})
	}
}

func TestNormalizeUploadInfoContent_ConvertsHTMLPages(t *testing.T) {
	for _, c := range []struct{ filename, contentType string }{
		{"page.html", "text/html; charset=utf-8"},
		{"page", "text/plain"},
		{"page.htm", "application/octet-stream"},
	} {
		_, _, data := NormalizeUploadInfoContent(c.filename, c.contentType, []byte("intro <div>hello</div>"))
		if string(data) != "intro hello" {
			t.Errorf("%s (%s): converted = %q, want %q", c.filename, c.contentType, data, "intro hello")
		}
	}
}

func TestFetchRemoteFileSafely_PDFAddsExtension(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.7 fake pdf"))
	}))
	defer server.Close()

	origAssert := common.AssertURLSafeWithContext
	origPinned := PinnedHTTPClient
	common.AssertURLSafeWithContext = func(ctx context.Context, rawURL string) (string, string, error) {
		return "127.0.0.1", "127.0.0.1", nil
	}
	PinnedHTTPClient = func(hostname, resolvedIP string, timeout time.Duration) *http.Client {
		return server.Client()
	}
	t.Cleanup(func() {
		common.AssertURLSafeWithContext = origAssert
		PinnedHTTPClient = origPinned
	})

	ctx := t.Context()
	data, headers, _, err := FetchRemoteFileSafely(ctx, server.URL+"/report", 100<<20)
	if err != nil {
		t.Fatalf("FetchRemoteFileSafely failed: %v", err)
	}
	if ct := headers.Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("Content-Type = %q, want application/pdf", ct)
	}
	if !bytes.Equal(data, []byte("%PDF-1.7 fake pdf")) {
		t.Fatalf("data = %q, want %%PDF-1.7 fake pdf", string(data))
	}
}

func TestFetchRemoteFileSafely_ReturnsContentAndHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body>Hello World</body></html>`))
	}))
	defer server.Close()

	origAssert := common.AssertURLSafeWithContext
	origPinned := PinnedHTTPClient
	common.AssertURLSafeWithContext = func(ctx context.Context, rawURL string) (string, string, error) {
		return "127.0.0.1", "127.0.0.1", nil
	}
	PinnedHTTPClient = func(hostname, resolvedIP string, timeout time.Duration) *http.Client {
		return server.Client()
	}
	t.Cleanup(func() {
		common.AssertURLSafeWithContext = origAssert
		PinnedHTTPClient = origPinned
	})

	ctx := t.Context()
	data, headers, finalURL, err := FetchRemoteFileSafely(ctx, server.URL+"/page", 100<<20)
	if err != nil {
		t.Fatalf("FetchRemoteFileSafely failed: %v", err)
	}
	if ct := headers.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if finalURL != server.URL+"/page" {
		t.Fatalf("finalURL = %q, want %q", finalURL, server.URL+"/page")
	}
	if !bytes.Equal(data, []byte(`<html><body>Hello World</body></html>`)) {
		t.Fatalf("data = %q", string(data))
	}
}

func TestFetchRemoteFileSafelyTimeout(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	originalClient := PinnedHTTPClient
	var clientTimeout time.Duration
	PinnedHTTPClient = func(hostname, resolvedIP string, timeout time.Duration) *http.Client {
		client := originalClient(hostname, resolvedIP, timeout)
		clientTimeout = client.Timeout
		return client
	}
	t.Cleanup(func() { PinnedHTTPClient = originalClient })

	for _, tc := range []struct {
		name     string
		env      string
		explicit time.Duration
		want     time.Duration
	}{
		{name: "default", want: 60 * time.Second},
		{name: "configured", env: "2m", want: 2 * time.Minute},
		{name: "malformed", env: "invalid", want: 60 * time.Second},
		{name: "zero", env: "0s", want: 60 * time.Second},
		{name: "negative", env: "-1s", want: 60 * time.Second},
		{name: "explicit", env: "2m", explicit: 30 * time.Second, want: 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REMOTE_FILE_DOWNLOAD_TIMEOUT", tc.env)
			var err error
			if tc.explicit > 0 {
				_, _, _, err = FetchRemoteFileSafelyWithTimeout(t.Context(), server.URL, 1024, tc.explicit)
			} else {
				_, _, _, err = FetchRemoteFileSafely(t.Context(), server.URL, 1024)
			}
			if err != nil {
				t.Fatal(err)
			}
			if clientTimeout != tc.want {
				t.Fatalf("HTTP client timeout = %v, want %v", clientTimeout, tc.want)
			}
		})
	}
}

func TestFetchRemoteFileSafelyCancelsDNS(t *testing.T) {
	for _, redirect := range []bool{false, true} {
		t.Run(fmt.Sprintf("redirect=%t", redirect), func(t *testing.T) {
			started := make(chan struct{}, 4)
			release := make(chan struct{})
			previousResolver := net.DefaultResolver
			net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
					return nil, errors.New("DNS test released")
				}
			}}
			t.Cleanup(func() { net.DefaultResolver = previousResolver })
			defer close(release)
			t.Setenv(common.EnvAllowAnyHost, "true")
			target := "http://blocked-dns.invalid/image.png"
			if redirect {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, "http://blocked-dns.invalid/image.png", http.StatusFound)
				}))
				defer server.Close()
				target = server.URL
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, _, _, err := FetchRemoteFileSafely(ctx, target, 1024); done <- err }()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("DNS lookup did not start")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("fetch error = %v, want cancellation", err)
				}
			case <-time.After(time.Second):
				t.Fatal("fetch did not stop during DNS lookup")
			}
		})
	}
}
