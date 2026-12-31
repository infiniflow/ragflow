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

package common

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestDriverHTTPClientLogsProviderRequestAndResponseWhenEnabled(t *testing.T) {
	t.Setenv(EnvLLMDebug, "true")
	resetSharedHTTPClients(t)
	core, logs := observer.New(zapcore.WarnLevel)
	previousLogger := Logger
	Logger = zap.New(core)
	t.Cleanup(func() {
		Logger = previousLogger
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/rerank" {
			t.Fatalf("path = %q, want /v1/rerank", r.URL.Path)
		}
		fmt.Fprint(w, `{"answer":"ok","access_token":"response-secret"}`)
	}))
	defer server.Close()

	client := GetSchemeSafeHTTPClient()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/v1/rerank?key=request-secret", strings.NewReader(`{"query":"hello","api_key":"payload-secret"}`))
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if _, err = io.ReadAll(resp.Body); err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if err = resp.Body.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("provider log count = %d, want 1", len(entries))
	}
	if entries[0].Level != zapcore.WarnLevel {
		t.Errorf("provider log level = %s, want warn", entries[0].Level)
	}
	message := entries[0].Message
	if strings.Contains(message, `\"`) {
		t.Errorf("provider log contains escaped JSON: %q", message)
	}
	if !strings.Contains(message, `payload={"api_key":"[REDACTED]","query":"hello"}`) {
		t.Errorf("provider log payload is not raw redacted JSON: %q", message)
	}
	if !strings.Contains(message, `response_code=200 took=`) || !strings.Contains(message, ` first-token=`) || !strings.Contains(message, ` response_body={"access_token":"[REDACTED]","answer":"ok"}`) {
		t.Errorf("provider log response is not raw redacted JSON: %q", message)
	}
	if strings.Contains(message, "request-secret") || strings.Contains(message, "payload-secret") || strings.Contains(message, "response-secret") {
		t.Errorf("provider log contains an unredacted secret: %q", message)
	}
}

func captureLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zapcore.WarnLevel)
	previous := Logger
	Logger = zap.New(core)
	t.Cleanup(func() { Logger = previous })
	return logs
}

// A form carries the API key as a field, in a request to SoMark for example.
func TestProviderLoggingRedactsForms(t *testing.T) {
	var parts strings.Builder
	writer := multipart.NewWriter(&parts)
	for _, field := range [][2]string{{"api_key", "sk-secret"}, {"lang", "zh"}, {"access_token", "sk-secret"}} {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	file, err := writer.CreateFormFile("file", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(file, "first line\r\nlast line")
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"api_key": {"sk-secret"}, "lang": {"zh"}}.Encode()
	for name, tc := range map[string]struct {
		contentType, body string
		want              []string
	}{
		"form":                {"application/x-www-form-urlencoded", form, []string{"api_key=%5BREDACTED%5D&lang=zh"}},
		"form with a charset": {"application/x-www-form-urlencoded; charset=utf-8", form, []string{"lang=zh"}},
		"broken form":         {"application/x-www-form-urlencoded", "api_key=sk-secret&%zz", []string{redactedLogValue}},
		"multipart form":      {writer.FormDataContentType(), parts.String(), []string{"\r\n\r\nzh\r\n", "first line\r\nlast line", redactedLogValue}},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			sent := ""
			transport := &providerLoggingTransport{now: time.Now, base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				raw, err := io.ReadAll(req.Body)
				sent = string(raw)
				return &http.Response{StatusCode: http.StatusOK}, err
			})}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://provider.example/", strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", tc.contentType)
			if _, err := transport.RoundTrip(req); err != nil || sent != tc.body {
				t.Fatalf("the provider got %q, err = %v", sent, err)
			}
			if logs.Len() != 1 {
				t.Fatalf("provider log count = %d, want 1", logs.Len())
			}
			message := logs.All()[0].Message
			if strings.Contains(message, "sk-secret") {
				t.Fatalf("the log contains the key: %q", message)
			}
			for _, want := range tc.want {
				if !strings.Contains(message, want) {
					t.Errorf("the log lacks %q: %q", want, message)
				}
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestGetMaxDocumentUploadBytes(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int64
	}{
		{name: "default", want: DefaultMaxDocumentUploadBytes},
		{name: "configured", value: "4096", want: 4096},
		{name: "invalid uses default", value: "invalid", want: DefaultMaxDocumentUploadBytes},
		{name: "nonpositive uses default", value: "0", want: DefaultMaxDocumentUploadBytes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvMaxDocumentUploadSize, tt.value)
			if got := GetMaxDocumentUploadBytes(); got != tt.want {
				t.Fatalf("GetMaxDocumentUploadBytes() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestProviderLoggingRecordsTimingsAndTruncatesVectors(t *testing.T) {
	core, logs := observer.New(zapcore.InfoLevel)
	previousLogger := Logger
	Logger = zap.New(core)
	t.Cleanup(func() {
		Logger = previousLogger
	})

	startedAt := time.Unix(100, 0)
	times := []time.Time{
		startedAt,
		startedAt.Add(time.Second),
		startedAt.Add(3 * time.Second),
	}
	timeIndex := 0
	transport := &providerLoggingTransport{
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"data":[{"embedding":[0.1,0.2,0.3,0.4,0.5]}],"vectors":[[1,2,3,4],[5,6]]}`)),
				Request:    req,
			}, nil
		}),
		now: func() time.Time {
			current := times[timeIndex]
			timeIndex++
			return current
		},
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://provider.example/v1/embeddings", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	if _, err = io.ReadAll(resp.Body); err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if err = resp.Body.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("provider log count = %d, want 1", len(entries))
	}
	message := entries[0].Message
	if !strings.Contains(message, "took=3s first-token=1s") {
		t.Errorf("provider log timings = %q, want took=3s first-token=1s", message)
	}
	if !strings.Contains(message, `response_body={"data":[{"embedding":[0.1,0.2,0.3]}],"vectors":[[1,2,3],[5,6]]}`) {
		t.Errorf("provider log did not truncate vectors: %q", message)
	}
	if strings.Contains(message, "0.4") || strings.Contains(message, "0.5") || strings.Contains(message, "[1,2,3,4]") {
		t.Errorf("provider log contains vector values after the first three: %q", message)
	}
}

type trackingReadCloser struct {
	reader io.Reader
	reads  int
}

func (r *trackingReadCloser) Read(p []byte) (int, error) {
	r.reads++
	return r.reader.Read(p)
}

func (r *trackingReadCloser) Close() error {
	return nil
}

func TestProviderLoggingDisabledAvoidsPayloadWork(t *testing.T) {
	t.Setenv(EnvLLMDebug, "")
	core, logs := observer.New(zapcore.InfoLevel)
	previousLogger := Logger
	Logger = zap.New(core)
	t.Cleanup(func() {
		Logger = previousLogger
	})

	payload := &trackingReadCloser{reader: strings.NewReader(`{"query":"hello"}`)}
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNoContent,
			Header:     make(http.Header),
			Body:       http.NoBody,
			Request:    req,
		}, nil
	})
	transport := NewProviderLoggingTransport(&base)
	if transport != &base {
		t.Fatalf("disabled provider logging returned %T, want the original transport", transport)
	}
	client := &http.Client{Transport: transport}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://provider.example/v1/rerank", payload)
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if resp.Body != http.NoBody {
		t.Fatalf("response body was wrapped while LLM_DEBUG is disabled")
	}
	_ = resp.Body.Close()

	if payload.reads != 0 {
		t.Fatalf("request body reads = %d, want 0 while LLM_DEBUG is disabled", payload.reads)
	}
	if count := logs.Len(); count != 0 {
		t.Fatalf("provider log count = %d, want 0", count)
	}
}

// resetSharedHTTPClients drops the process-wide client cache so the next Get*
// call rebuilds it under the test's environment, and restores the previous
// cache afterwards. A test that changed the env must not leave a client built
// from it behind for later tests.
func resetSharedHTTPClients(t *testing.T) {
	t.Helper()
	previousSSRF, previousSchemeSafe, previousLongCall := ssrfHTTPClient, schemeSafeHTTPClient, schemeSafeLongCallHTTPClient
	ssrfHTTPClient = sync.OnceValue(newSSRFHTTPClient)
	schemeSafeHTTPClient = sync.OnceValue(newSchemeSafeHTTPClient)
	schemeSafeLongCallHTTPClient = sync.OnceValue(newSchemeSafeLongCallHTTPClient)
	t.Cleanup(func() {
		ssrfHTTPClient, schemeSafeHTTPClient, schemeSafeLongCallHTTPClient = previousSSRF, previousSchemeSafe, previousLongCall
	})
}

// TestSchemeSafeLongCallHTTPClientHasNoResponseHeaderTimeout pins the client
// used by synchronous endpoints: neither the shared default nor the override
// may cut a call that its context deadline still allows.
func TestSchemeSafeLongCallHTTPClientHasNoResponseHeaderTimeout(t *testing.T) {
	for _, value := range []string{"", "15s"} {
		t.Run("override="+value, func(t *testing.T) {
			t.Setenv(EnvLLMHTTPResponseHeaderTimeout, value)
			resetSharedHTTPClients(t)

			client := GetSchemeSafeLongCallHTTPClient()
			if got := responseHeaderTimeoutOf(t, client); got != 0 {
				t.Errorf("long-call response header timeout = %v, want none", got)
			}
			if client == GetSchemeSafeHTTPClient() {
				t.Error("long-call client must not be the shared scheme-safe client")
			}
		})
	}
}

func TestSharedHTTPClientsConcurrentInitialization(t *testing.T) {
	for _, tc := range []struct {
		name string
		get  func() *http.Client
	}{
		{name: "SSRF", get: GetSSRFHTTPClient},
		{name: "SchemeSafe", get: GetSchemeSafeHTTPClient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetSharedHTTPClients(t)
			t.Setenv(EnvLLMHTTPResponseHeaderTimeout, "17s")
			const workers = 64
			clients := make([]*http.Client, workers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range clients {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					clients[i] = tc.get()
				}()
			}
			close(start)
			wg.Wait()

			client := clients[0]
			if client == nil {
				t.Fatal("shared HTTP client is nil")
			}
			for i, got := range clients {
				if got != client {
					t.Errorf("worker %d got client %p, want %p", i, got, client)
				}
			}
			if got := tc.get(); got != client {
				t.Errorf("subsequent call got client %p, want %p", got, client)
			}
			if got := responseHeaderTimeoutOf(t, client); got != 17*time.Second {
				t.Errorf("response header timeout = %v, want 17s", got)
			}
		})
	}
}

func responseHeaderTimeoutOf(t *testing.T, client *http.Client) time.Duration {
	t.Helper()
	rt := client.Transport
	if logging, ok := rt.(*providerLoggingTransport); ok {
		rt = logging.base
	}
	var inner http.RoundTripper
	switch tr := rt.(type) {
	case *schemeSafeTransport:
		inner = tr.base
	case *strictSSRFTransport:
		inner = tr.base
	default:
		t.Fatalf("inner transport = %T, want scheme-safe or SSRF transport", rt)
	}
	transport, ok := inner.(*http.Transport)
	if !ok {
		t.Fatalf("inner transport base = %T, want *http.Transport", inner)
	}
	return transport.ResponseHeaderTimeout
}

func TestProviderHTTPClientResponseHeaderTimeoutDefaults(t *testing.T) {
	t.Setenv(EnvLLMHTTPResponseHeaderTimeout, "")
	resetSharedHTTPClients(t)

	if got := responseHeaderTimeoutOf(t, GetSchemeSafeHTTPClient()); got != schemeSafeResponseHeaderTimeoutDefault {
		t.Errorf("scheme-safe response header timeout = %v, want %v", got, schemeSafeResponseHeaderTimeoutDefault)
	}
	if got := responseHeaderTimeoutOf(t, GetSSRFHTTPClient()); got != ssrfResponseHeaderTimeoutDefault {
		t.Errorf("SSRF response header timeout = %v, want %v", got, ssrfResponseHeaderTimeoutDefault)
	}
}

func TestProviderHTTPClientResponseHeaderTimeoutOverride(t *testing.T) {
	t.Setenv(EnvLLMHTTPResponseHeaderTimeout, "15s")
	resetSharedHTTPClients(t)

	if got := responseHeaderTimeoutOf(t, GetSchemeSafeHTTPClient()); got != 15*time.Second {
		t.Errorf("scheme-safe response header timeout = %v, want 15s", got)
	}
	if got := responseHeaderTimeoutOf(t, GetSSRFHTTPClient()); got != 15*time.Second {
		t.Errorf("SSRF response header timeout = %v, want 15s", got)
	}
}

func TestProviderHTTPClientResponseHeaderTimeoutIgnoresInvalidValues(t *testing.T) {
	for _, value := range []string{"not-a-duration", "0s", "-5s", "30"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(EnvLLMHTTPResponseHeaderTimeout, value)
			resetSharedHTTPClients(t)

			if got := responseHeaderTimeoutOf(t, GetSchemeSafeHTTPClient()); got != schemeSafeResponseHeaderTimeoutDefault {
				t.Errorf("scheme-safe response header timeout = %v, want default %v for %q", got, schemeSafeResponseHeaderTimeoutDefault, value)
			}
			if got := responseHeaderTimeoutOf(t, GetSSRFHTTPClient()); got != ssrfResponseHeaderTimeoutDefault {
				t.Errorf("SSRF response header timeout = %v, want default %v for %q", got, ssrfResponseHeaderTimeoutDefault, value)
			}
		})
	}
}

func TestParseRequestIntPositiveRejectsNegativeWithoutFormatArtifact(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	for _, parameter := range []string{"-1", "-42"} {
		got, err := ParseRequestIntPositive(c, parameter, "page", 1)
		if err == nil {
			t.Fatalf("ParseRequestIntPositive(%q) error = nil, want a rejection", parameter)
		}
		if got != 1 {
			t.Errorf("ParseRequestIntPositive(%q) = %d, want the default 1", parameter, got)
		}
		if want := "page must be a positive integer or zero"; err.Error() != want {
			t.Errorf("ParseRequestIntPositive(%q) error = %q, want %q", parameter, err.Error(), want)
		}
	}
}

func TestNewSSRFHTTPClientDoesNotMutateSingleton(t *testing.T) {
	resetSharedHTTPClients(t)
	shared := GetSSRFHTTPClient()
	custom := NewSSRFHTTPClient(45 * time.Second)

	if custom == shared {
		t.Fatal("NewSSRFHTTPClient returned the shared singleton pointer")
	}
	if custom.Transport != shared.Transport {
		t.Fatal("NewSSRFHTTPClient did not reuse the shared SSRF transport")
	}
	if custom.Timeout != 45*time.Second || shared.Timeout != 0 {
		t.Fatalf("custom.Timeout=%v shared.Timeout=%v, want 45s and 0", custom.Timeout, shared.Timeout)
	}
	if custom.CheckRedirect == nil || shared.CheckRedirect != nil {
		t.Fatal("NewSSRFHTTPClient must set CheckRedirect without mutating GetSSRFHTTPClient()")
	}
}

func TestCheckSSRFRedirect(t *testing.T) {
	t.Run("enforces 10-hop redirect limit", func(t *testing.T) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com/next", nil)
		via := make([]*http.Request, 10)
		for i := range via {
			via[i] = req
		}
		if err := CheckSSRFRedirect(req, via); err == nil || !strings.Contains(err.Error(), "10 redirects") {
			t.Fatalf("err = %v, want 10-redirect limit error", err)
		}
	})

	t.Run("refuses cross-origin redirect when Authorization was stripped from req.Header", func(t *testing.T) {
		t.Setenv(EnvAllowAnyHost, "1")
		initial, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.example.com/v1/models", nil)
		initial.Header.Set("Authorization", "Bearer top-secret")
		// Go's net/http strips Authorization from req.Header on cross-host redirects.
		next, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://evil.example.net/models", nil)

		err := CheckSSRFRedirect(next, []*http.Request{initial})
		if err == nil || !strings.Contains(err.Error(), "refusing redirect") {
			t.Fatalf("err = %v, want cross-origin redirect refusal", err)
		}
		if strings.Contains(err.Error(), "top-secret") {
			t.Fatalf("error leaked secret: %q", err.Error())
		}
	})

	t.Run("refuses HTTPS to HTTP downgrade", func(t *testing.T) {
		t.Setenv(EnvAllowAnyHost, "1")
		initial, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.example.com/v1", nil)
		next, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://api.example.com/v1", nil)

		err := CheckSSRFRedirect(next, []*http.Request{initial})
		if err == nil || !strings.Contains(err.Error(), "HTTPS to HTTP") {
			t.Fatalf("err = %v, want HTTPS->HTTP downgrade refusal", err)
		}
	})

	t.Run("normalizes IPv6 origin and default ports", func(t *testing.T) {
		t.Setenv(EnvAllowAnyHost, "1")
		initial, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://[::1]:80/a", nil)
		initial.Header.Set("X-Api-Key", "k")
		next, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://[::1]/b", nil)
		next.Header.Set("X-Api-Key", "k")

		if err := CheckSSRFRedirect(next, []*http.Request{initial}); err != nil {
			t.Fatalf("same-origin IPv6 redirect with default port failed: %v", err)
		}
	})

	t.Run("normalizes equivalent numeric ports and rejects different ports", func(t *testing.T) {
		t.Setenv(EnvAllowAnyHost, "1")
		initial, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:08080/v1/models", nil)
		initial.Header.Set("Authorization", "Bearer top-secret")
		samePort, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:8080/v2/models", nil)
		samePort.Header.Set("Authorization", "Bearer top-secret")

		if err := CheckSSRFRedirect(samePort, []*http.Request{initial}); err != nil {
			t.Fatalf("equivalent numeric port redirect 08080 -> 8080 failed: %v", err)
		}

		diffPort, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:8081/v2/models", nil)
		diffPort.Header.Set("Authorization", "Bearer top-secret")
		if err := CheckSSRFRedirect(diffPort, []*http.Request{initial}); err == nil || !strings.Contains(err.Error(), "refusing redirect") {
			t.Fatalf("different port redirect 08080 -> 8081 err = %v, want cross-origin redirect refusal", err)
		}
	})

	t.Run("blocks redirect to internal address by default", func(t *testing.T) {
		t.Setenv(EnvAllowAnyHost, "")
		initial, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://public.example.com/a", nil)
		next, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)

		err := CheckSSRFRedirect(next, []*http.Request{initial})
		var blocked *NonPublicAddressError
		if !errors.As(err, &blocked) || blocked.Address != "169.254.169.254" {
			t.Fatalf("err = %v, want NonPublicAddressError(169.254.169.254)", err)
		}
	})
}

func TestFormatSSRFRequestErrorAndRedactSecret(t *testing.T) {
	const secret = "sk-live-secret-999"

	t.Run("actionable non-public error preserves NonPublicAddressError and sanitizes credentials", func(t *testing.T) {
		raw := &url.Error{
			Op:  "Get",
			URL: "http://user:pass@127.0.0.1:8080/v1?token=" + secret,
			Err: &NonPublicAddressError{Address: "127.0.0.1"},
		}
		err := FormatSSRFRequestError("LocalAI outbound request", raw, secret)
		var blocked *NonPublicAddressError
		if !errors.As(err, &blocked) || blocked.Address != "127.0.0.1" {
			t.Fatalf("errors.As(NonPublicAddressError) failed for %v", err)
		}
		if !strings.Contains(err.Error(), EnvAllowAnyHost) {
			t.Fatalf("error %q missing %s guidance", err.Error(), EnvAllowAnyHost)
		}
		for _, leaked := range []string{"user:pass", "token=", secret} {
			if strings.Contains(err.Error(), leaked) {
				t.Fatalf("blocked error leaked %q: %q", leaked, err.Error())
			}
		}
	})

	t.Run("sanitizes wrapped url.Error without mutating original and preserves outer context", func(t *testing.T) {
		origURL := "https://user:" + secret + "@example.com/v1/models?token=" + secret
		urlErr := &url.Error{Op: "Get", URL: origURL, Err: errors.New("denied: " + secret)}
		wrapped := errors.Join(errors.New("outer"), urlErr)

		err := FormatSSRFRequestError("outbound request", wrapped, secret)
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("formatted error leaked secret: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "outer") {
			t.Fatalf("formatted error dropped outer wrapper context: %q", err.Error())
		}
		if urlErr.URL != origURL {
			t.Fatalf("FormatSSRFRequestError mutated original url.Error.URL to %q", urlErr.URL)
		}
	})

	t.Run("empty or whitespace secret is a no-op", func(t *testing.T) {
		if got := RedactSecret("connection refused", ""); got != "connection refused" {
			t.Fatalf("RedactSecret empty = %q", got)
		}
		if got := RedactSecret("connection refused", "   "); got != "connection refused" {
			t.Fatalf("RedactSecret whitespace = %q", got)
		}
	})

	t.Run("sanitizes malformed Location redirect parse error through http.Client.Do", func(t *testing.T) {
		t.Setenv(EnvAllowAnyHost, "1")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://user:redirect-pass@example.com:bad/models?token=query-secret")
			w.WriteHeader(http.StatusFound)
		}))
		defer srv.Close()

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/models", nil)
		if err != nil {
			t.Fatalf("NewRequestWithContext: %v", err)
		}
		_, doErr := NewSSRFHTTPClient(5 * time.Second).Do(req)
		if doErr == nil {
			t.Fatal("expected error for malformed Location header")
		}

		formatted := FormatSSRFRequestError("outbound request", doErr, secret)
		for _, leaked := range []string{"redirect-pass", "query-secret", "user:"} {
			if strings.Contains(formatted.Error(), leaked) {
				t.Fatalf("formatted malformed-Location error leaked %q: %q", leaked, formatted.Error())
			}
		}
		if !strings.Contains(formatted.Error(), "invalid redirect location") {
			t.Fatalf("formatted error = %q, want 'invalid redirect location'", formatted.Error())
		}
		var urlErr *url.Error
		if !errors.As(formatted, &urlErr) {
			t.Fatalf("formatted error %v does not unwrap to *url.Error", formatted)
		}
	})
}
