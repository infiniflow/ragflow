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

//go:build cgo && !ee

package component

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

type ovisOCR3GroupFixture struct {
	db       *gorm.DB
	lookups  int
	requests atomic.Int32
}

// CE's group writer is a no-op. A second resolution observes the decision
// to fail over without changing the availability of any actual member.
func newOvisOCR3GroupFixture(t *testing.T, group string, firstStatus int) *ovisOCR3GroupFixture {
	t.Helper()
	db, _, _ := tenantPDFParserFixture(t, "OvisOCR3")
	fixture := &ovisOCR3GroupFixture{db: db}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		if firstStatus != 0 && r.Header.Get("Authorization") == "Bearer fixture-key-a" {
			http.Error(w, "failed", firstStatus)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	t.Cleanup(server.Close)

	original := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = original })
	members := []string{"model-a", "model-b"}
	resolveModelConfig = func(ctx context.Context, db *gorm.DB, tenant string, kind entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		fixture.lookups++
		if ref != group || fixture.lookups > len(members) {
			return nil, "", "", nil, 0, errors.New("no more members")
		}
		id := members[fixture.lookups-1]
		driver, name, member, cfg, limit, err := original(ctx, db, tenant, kind, id)
		if err != nil {
			t.Fatal(err)
		}
		cfg.BaseURL = &server.URL
		return driver, name, member, cfg, limit, nil
	}
	return fixture
}

func makePDFWithUnrenderableLastPage(t *testing.T, pages int) []byte {
	t.Helper()
	data := makeTestPDF(pages)
	offset := bytes.LastIndex(data, []byte("612 792"))
	if offset < 0 {
		t.Fatal("missing test page dimensions")
	}
	// A positive width that rounds to zero pixels passes the size check
	// but fails during rendering. Keep the object offsets intact.
	copy(data[offset:], "0.1 792")
	return data
}

func TestOvisOCR3PDFGroupFailover(t *testing.T) {
	const group = "gp-0123456789abcdef0123456789abcdef"
	pdf := makeTestPDF(1)
	for _, tc := range []struct {
		name     string
		data     []byte
		pages    []any
		status   int
		wantErr  string
		lookups  int
		requests int32
	}{
		{"malformed PDF", []byte("%PDF-1.4\nbroken"), nil, 0, "pdfium", 1, 0},
		{"out of range", pdf, []any{[]any{2, 2}}, 0, "no PDF pages selected", 1, 0},
		{"first page render", makePDFWithUnrenderableLastPage(t, 1), nil, 0, "render page 1", 1, 0},
		{"later page render", makePDFWithUnrenderableLastPage(t, 2), nil, 0, "render page 2", 1, 1},
		{"payload rejected", pdf, nil, http.StatusRequestEntityTooLarge, "413", 1, 1},
		{"invalid credentials", pdf, nil, http.StatusUnauthorized, "", 2, 2},
		{"rate limited", pdf, nil, http.StatusTooManyRequests, "", 2, 2},
		{"member unavailable", pdf, nil, http.StatusServiceUnavailable, "", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newOvisOCR3GroupFixture(t, group, tc.status)
			setup := schema.ParserSetup{"parse_method": "ovisocr3", "layout_recognizer": group, "pages": tc.pages}
			result, handled, err := maybeDispatchTenantPDFParser(t.Context(), fixture.db, "test.pdf", tc.data, "tenant-1", setup)
			if !handled || fixture.lookups != tc.lookups || fixture.requests.Load() != tc.requests {
				t.Fatalf("handled=%v lookups=%d requests=%d err=%v", handled, fixture.lookups, fixture.requests.Load(), err)
			}
			if tc.wantErr == "" {
				if err != nil || !result.Produced() {
					t.Fatalf("second member did not serve the retry: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || result.Produced() {
				t.Fatalf("expected original %q error without a partial result, got %v", tc.wantErr, err)
			}
			var status *modelModule.APIStatusError
			if tc.status == http.StatusRequestEntityTooLarge && (!errors.As(err, &status) || status.Status != tc.status) {
				t.Fatalf("lost HTTP error: %v", err)
			}
		})
	}
}
