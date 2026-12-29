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

//go:build cgo

package models

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/common"
)

type ovisOCR3UsageCase struct {
	name    string
	failAt  int32
	reply   string
	wantErr string
	usage   *common.ModelUsage
	billed  int
}

func (tc ovisOCR3UsageCase) servePages(t *testing.T, success string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if page := calls.Add(1); tc.failAt != 0 && page != tc.failAt {
			fmt.Fprint(w, success)
		} else if tc.reply == "" {
			http.Error(w, "failed", http.StatusServiceUnavailable)
		} else {
			fmt.Fprint(w, tc.reply)
		}
	}))
	t.Cleanup(server.Close)
	return server, calls
}

func (tc ovisOCR3UsageCase) checkResult(t *testing.T, result *OCRFileResponse, err error, calls int32) {
	t.Helper()
	if tc.failAt == 0 {
		if err != nil || result == nil || len(result.Pages) != 3 {
			t.Fatalf("expected all pages, got %v", err)
		}
		return
	}
	if result != nil || err == nil || !strings.Contains(err.Error(), tc.wantErr) || calls != tc.failAt {
		t.Fatalf("expected the original page error and no partial result at page %d, got %d calls and error %v", tc.failAt, calls, err)
	}
	var status *APIStatusError
	if tc.reply == "" && (!errors.As(err, &status) || status.Status != http.StatusServiceUnavailable) {
		t.Fatalf("lost HTTP status: %v", err)
	}
}

func (tc ovisOCR3UsageCase) checkUsage(t *testing.T, writes int) {
	t.Helper()
	wantWrites := 0
	if tc.billed > 0 {
		wantWrites = 1
	}
	if writes != wantWrites {
		t.Errorf("usage writes = %d, want %d", writes, wantWrites)
	}
	if u := tc.usage; u != nil && (u.InputTokens != 7*tc.billed || u.OutputTokens != 3*tc.billed || u.TotalTokens != 10*tc.billed) {
		t.Errorf("got %d/%d/%d tokens for %d billed pages", u.InputTokens, u.OutputTokens, u.TotalTokens, tc.billed)
	}
}

func TestOvisOCR3PDFUsage(t *testing.T) {
	// Three blank pages with different sizes.
	pdf, err := os.ReadFile("../../deepdoc/parser/pdf/pdfium/testdata/page_sizes.pdf")
	if err != nil {
		t.Fatal(err)
	}
	const tokens = `"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}`
	const ok = `{"choices":[{"message":{"content":"ok"}}],` + tokens + `}`
	const truncated = `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}],` + tokens + `}`
	const missing = `{"choices":[{"message":{"content":null}}],` + tokens + `}`
	model := "ATH-MaaS/OvisOCR3"
	for _, tc := range []ovisOCR3UsageCase{
		{"all pages", 0, ok, "", &common.ModelUsage{}, 3},
		{"last page unavailable", 3, "", "503", &common.ModelUsage{}, 2},
		{"first page unavailable", 1, "", "503", &common.ModelUsage{}, 0},
		{"no usage requested", 3, "", "503", nil, 0},
		{"truncated last page", 3, truncated, "length", &common.ModelUsage{}, 3},
		{"missing content", 1, missing, "no page content", &common.ModelUsage{}, 1},
		{"no choices", 1, `{"choices":[],` + tokens + `}`, "no choices", &common.ModelUsage{}, 1},
		{"malformed response", 2, `{` + tokens + `,`, "response:", &common.ModelUsage{}, 1},
		{"blank pages", 0, `{"choices":[{"message":{"content":""}}],` + tokens + `}`, "", &common.ModelUsage{}, 3},
		{"no usage returned", 0, `{"choices":[{"message":{"content":""}}]}`, "", &common.ModelUsage{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, calls := tc.servePages(t, ok)
			driver := newOvisOCR3Model(nil, URLSuffix{Chat: "chat/completions"})
			driver.baseModel.httpClient = server.Client()
			var writes int
			collect := driver.collectUsage
			driver.collectUsage = func(usage *common.ModelUsage, total *TokenUsage) error {
				writes++
				return collect(usage, total)
			}
			cfg := &APIConfig{BaseURL: &server.URL}
			result, err := driver.OCRFile(t.Context(), &model, pdf, nil, cfg, nil, tc.usage)
			tc.checkResult(t, result, err, calls.Load())
			tc.checkUsage(t, writes)
		})
	}
}
