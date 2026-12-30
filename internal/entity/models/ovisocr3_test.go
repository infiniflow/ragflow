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
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/common"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestOvisOCR3Factory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("OvisOCR3", nil, URLSuffix{Chat: "chat/completions", Models: "models"})
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []ModelDriver{driver, driver.NewInstance(nil)} {
		if model.Name() != "ovisocr3" {
			t.Fatalf("OvisOCR3 resolved to %T (%q), want ovisocr3", model, model.Name())
		}
		if _, ok := model.(ImageOCREndpointResolver); !ok {
			t.Fatalf("%T cannot resolve a configured image OCR endpoint", model)
		}
	}
}

func TestOvisOCR3Markdown(t *testing.T) {
	const table = "<table><tr><td>某型号</td></tr></table>"
	const text = "# 订货单\n\n" + table + "\n\n$E=mc^2$"
	const region = `<img src="images/bbox_1_20_630_999.jpg" />`
	if got := ovisOCR3Markdown(text + "\n\n" + region); got != text {
		t.Fatalf("unexpected Markdown %q", got)
	}
	prefix := strings.Repeat("甲乙丙丁", 2000)
	if got := ovisOCR3Markdown(prefix + "\n" + strings.Repeat("数量", 52) + "数"); got != prefix+"\n数量数" {
		t.Error("repeated Unicode tail was not collapsed")
	}
	if got := ovisOCR3Markdown(strings.Repeat(table, 6)); got != strings.Repeat(table, 6) {
		t.Error("lost repeated rows on a short page")
	}
	tables := prefix + "\n" + strings.Repeat(table, 6)
	if got := ovisOCR3Markdown(tables); got != tables {
		t.Errorf("long page retained %d of 6 complete tables", strings.Count(got, table))
	}
	if got := ovisOCR3Markdown(tables + strings.Repeat("数量", 52)); got != tables+"数量" {
		t.Error("expected only the repeated text after the tables to collapse")
	}
	// The scan can start inside a tag if the preceding text shares the
	// suffix of a table, or in the whitespace between complete tables.
	for _, page := range []string{
		prefix + "ble>" + strings.Repeat(table, 6),
		prefix + "\n" + strings.Repeat("  <TABLE class=\"a\"><tr><td>2</td></tr></TABLE >\n", 6),
	} {
		if got := ovisOCR3Markdown(page); got != strings.TrimSpace(page) {
			t.Error("lost complete tables when the detected period was offset")
		}
	}
	for _, sep := range []string{"", "\n", " \n\t"} {
		for _, lead := range []string{"", sep} {
			page := prefix + lead + strings.Repeat("</table>"+sep, 20)
			if got := ovisOCR3Markdown(page); got != prefix+lead+"</table>" {
				t.Errorf("retained %d closing tags with leading %q and separator %q", strings.Count(got, "</table>"), lead, sep)
			}
		}
	}
}

func TestOvisOCR3NestedTableTail(t *testing.T) {
	const open = "<table><tr><td>"
	const close = "</td></tr></table>"
	prefix := strings.Repeat("甲乙丙丁", 2000) + "\n"
	for _, tc := range []struct {
		name, start, end string
	}{
		{"nested", prefix + strings.Repeat(open, 6) + "x", close},
		{"offset", prefix + strings.Repeat(open, 6) + "x", "\n  " + close},
		{"trailing separator", prefix + strings.Repeat("<table>", 6) + "x", "</table>\n"},
		{"stray tag and comment", prefix + "</table><!-- <table> -->" + strings.Repeat(open, 6) + "x", close},
		{"after complete tables", prefix + strings.Repeat(open+"x"+close, 6) + strings.Repeat(open, 6) + "y", close},
		{"mixed case", prefix + strings.Repeat(`<TABLE class="a"><tr><td>`, 6) + "z", "</td></tr></TABLE >"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := tc.start + strings.Repeat(tc.end, 6)
			want := strings.TrimSpace(page)
			if ovisOCR3Markdown(page) != want {
				t.Error("lost a required table closing group")
			}
			if ovisOCR3Markdown(page+strings.Repeat(tc.end, 14)) != want {
				t.Error("expected only the surplus groups to be removed")
			}
		})
	}
}

func observePageOCRLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	previous := common.Logger
	t.Cleanup(func() { common.Logger = previous })
	core, logs := observer.New(zap.DebugLevel)
	common.Logger = zap.New(core)
	return logs
}

func TestOvisOCR3TailDiagnostics(t *testing.T) {
	logs := observePageOCRLogs(t)
	prefix := strings.Repeat("甲乙丙丁", 2000) + "\n"
	if got := ovisOCR3Markdown(prefix + strings.Repeat(".", 100)); got != prefix+"." {
		t.Fatal("expected dot leader to match the existing collapse threshold")
	}
	entries := logs.All()
	if len(entries) != 1 || entries[0].Message != "OvisOCR3 collapsed a repeated tail" {
		t.Fatal("expected one content-free collapse diagnostic")
	}
	fields := entries[0].ContextMap()
	if len(fields) != 2 || fields["period_runes"] != int64(1) || fields["removed_repeats"] != int64(99) {
		t.Error("expected only the period and number of removed repeats")
	}
}

func ovisOCR3TestPNG(t *testing.T) []byte {
	t.Helper()
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewGray(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return input.Bytes()
}

func ovisOCR3RedirectServer(t *testing.T, forwarded *atomic.Int32) string {
	t.Helper()
	const answer = `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !bytes.Contains(body, []byte("data:image/png;base64,")) {
			t.Error("unexpected cross-origin request without a page")
		}
		forwarded.Add(1)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(other.Close)
	destination := other.URL + "/?token=private-location"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/ocr", http.StatusTemporaryRedirect)
		case "/ocr":
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || !bytes.Contains(body, []byte("data:image/png;base64,")) {
				t.Error("same-origin request lost the image")
			}
			_, _ = io.WriteString(w, answer)
		case "/chain":
			http.Redirect(w, r, "/away", http.StatusPermanentRedirect)
		case "/away":
			http.Redirect(w, r, destination, http.StatusTemporaryRedirect)
		case "/permanent":
			http.Redirect(w, r, destination, http.StatusPermanentRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestOvisOCR3PageRedirects(t *testing.T) {
	var forwarded atomic.Int32
	baseURL := ovisOCR3RedirectServer(t, &forwarded)
	input := ovisOCR3TestPNG(t)
	model, key := "ATH-MaaS/OvisOCR3", "test-key"
	for _, path := range []string{"same", "away", "permanent", "chain"} {
		driver := newOvisOCR3Model(nil, URLSuffix{Chat: path})
		for _, instance := range []ModelDriver{driver, driver.NewInstance(nil)} {
			for _, credential := range []*string{nil, &key} {
				cfg := &APIConfig{BaseURL: &baseURL, ApiKey: credential}
				res, err := instance.OCRFile(t.Context(), &model, input, nil, cfg, nil, nil)
				if path == "same" {
					if err != nil || res == nil || res.Text == nil || *res.Text != "ok" {
						t.Fatal("same-origin redirect failed")
					}
				} else if err == nil || res != nil {
					t.Errorf("accepted cross-origin redirect via %s (key set: %t)", path, credential != nil)
				} else if strings.Contains(err.Error(), "private-location") {
					t.Error("redirect error exposed the destination query")
				}
			}
		}
	}
	if got := forwarded.Load(); got != 0 {
		t.Errorf("another origin received %d OCR requests", got)
	}
}

func TestPageOCRDebugLogsExcludeDocument(t *testing.T) {
	t.Setenv(common.EnvLLMDebug, "true")
	logs := observePageOCRLogs(t)

	input := ovisOCR3TestPNG(t)
	const transcript = "synthetic-ocr-transcript"
	const rejected = "synthetic-rejected-page"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"public-model"}]}`))
		case "/denied":
			http.Error(w, rejected, http.StatusForbidden)
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"` + transcript + `"},"finish_reason":"stop"}]}`))
		}
	}))
	defer server.Close()
	// Shared clients may already have been initialized with LLM_DEBUG off.
	client := server.Client()
	client.Transport = common.NewProviderLoggingTransport(client.Transport)
	driver := newOvisOCR3Model(nil, URLSuffix{Chat: "chat/completions", Models: "models"})
	driver.baseModel.httpClient = client
	model := "ATH-MaaS/OvisOCR3"
	cfg := &APIConfig{BaseURL: &server.URL}
	result, err := driver.OCRFile(t.Context(), &model, input, nil, cfg, nil, nil)
	if err != nil || result == nil || result.Text == nil || *result.Text != transcript {
		t.Fatal("expected the synthetic transcript")
	}

	driver.baseModel.URLSuffix.Chat = "denied"
	_, err = driver.OCRFile(t.Context(), &model, input, nil, cfg, nil, nil)
	var status *APIStatusError
	if !errors.As(err, &status) || status.Status != http.StatusForbidden {
		t.Fatal("expected HTTP 403")
	}
	if strings.Contains(err.Error(), rejected) {
		t.Error("OCR error exposed the provider response")
	}

	// Model discovery on the same client must still produce diagnostics.
	if _, err := driver.ListModels(t.Context(), cfg); err != nil || logs.FilterMessageSnippet("public-model").Len() == 0 {
		t.Fatal("missing model discovery diagnostics")
	}
	for _, marker := range []string{"data:image/png;base64,", transcript, rejected} {
		if logs.FilterMessageSnippet(marker).Len() != 0 {
			t.Error("LLM_DEBUG exposed an OCR request or response")
		}
	}
}

func TestOvisOCR3RequestErrors(t *testing.T) {
	imageData := ovisOCR3TestPNG(t)
	const truncated = `{"choices":[{"message":{"content":"partial"},"finish_reason":"length"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected authorization on a keyless instance")
		}
		_, _ = w.Write([]byte(truncated))
	}))
	defer server.Close()
	driver := newOvisOCR3Model(nil, URLSuffix{Chat: "chat/completions"})
	driver.baseModel.httpClient = server.Client()
	cfg := &APIConfig{BaseURL: &server.URL}
	model := "ATH-MaaS/OvisOCR3"
	recognize := func(ctx context.Context, opts *OCRConfig) error {
		result, err := driver.OCRFile(ctx, &model, imageData, nil, cfg, opts, nil)
		if result != nil {
			t.Errorf("unexpected partial result: %+v", result)
		}
		return err
	}
	if err := recognize(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "length") {
		t.Fatalf("truncated page: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := recognize(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := recognize(t.Context(), &OCRConfig{Timeout: time.Nanosecond}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}
