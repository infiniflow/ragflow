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

package component

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func TestOvisOCR3PDFSelectedPage(t *testing.T) {
	db, composite, _ := tenantPDFParserFixture(t, "OvisOCR3")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Model string }
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key-b" ||
			json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "OvisOCR3-model" {
			t.Errorf("unexpected OCR request to %s for %q", r.URL.Path, req.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"# Invoice\n\n<table><tr><td>Qty</td></tr><tr><td>12</td></tr></table>"}}]}`))
	}))
	defer server.Close()
	setPageOCRFixtureEndpoint(t, db, server.URL)
	pdf := makeTestPDF(3)
	for _, ref := range []string{"model-b", composite} {
		setup := schema.ParserSetup{"parse_method": "ovisocr3", "layout_recognizer": ref, "pages": []any{[]any{2, 2}}}
		res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "file.pdf", pdf, map[string]any{"tenant_id": "tenant-1"}, map[string]schema.ParserSetup{"pdf": setup})
		if !handled || err != nil || res.Err != nil {
			t.Fatalf("ref %s: handled=%v err=%v result=%v", ref, handled, err, res.Err)
		}
		checkOvisOCR3Invoice(t, res)
	}
	if calls.Load() != 2 {
		t.Errorf("sent %d pages, want one per selector", calls.Load())
	}
}

func checkOvisOCR3Invoice(t *testing.T, res parser.ParseResult) {
	t.Helper()
	var heading, table bool
	for _, item := range res.JSON {
		fields := item.ToMap()
		if fields["page_number"] != 2 {
			t.Errorf("unexpected source page: %v", fields)
		}
		text, _ := fields["text"].(string)
		heading = heading || strings.Contains(text, "Invoice")
		if td, ok := fields["table"].(*entity.TableData); ok && td != nil {
			table = td.Page == 2 && len(td.Grid) == 2 && len(td.Grid[1]) == 1 && td.Grid[1][0].Text == "12"
		}
	}
	if !heading || !table || res.File["page_count"] != 3 {
		t.Errorf("unexpected parsed output: %v %v", res.JSON, res.File)
	}
}

func TestOvisOCR3InvalidSelection(t *testing.T) {
	pdf := makeTestPDF(1)
	for _, tc := range []struct {
		name, tenant, ref, table, field string
		value                           any
	}{
		{name: "missing selector", tenant: "tenant-1"},
		{name: "unknown model", tenant: "tenant-1", ref: "missing"},
		{name: "foreign tenant", tenant: "tenant-2", ref: "model-b"},
		{name: "catalog model not enrolled", tenant: "tenant-1", ref: "ATH-MaaS/OvisOCR3@b@OvisOCR3"},
		{name: "disabled composite model", tenant: "tenant-1", ref: "OvisOCR3-model@b@OvisOCR3", table: "tenant_model", field: "status", value: "inactive"},
		{name: "disabled model", tenant: "tenant-1", ref: "model-b", table: "tenant_model", field: "status", value: "inactive"},
		{name: "wrong type", tenant: "tenant-1", ref: "model-b", table: "tenant_model", field: "model_type", value: int(entity.ModelTypeChat)},
		{name: "disabled instance", tenant: "tenant-1", ref: "OvisOCR3-model@b@OvisOCR3", table: "tenant_model_instance", field: "status", value: "inactive"},
		{name: "mismatched provider", tenant: "tenant-1", ref: "model-b", table: "tenant_model_instance", field: "provider_id", value: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, requests := tenantPDFParserFixture(t, "OvisOCR3")
			if tc.table != "" {
				if err := db.Table(tc.table).Where("id IN ?", []string{"model-b", "instance-b"}).Update(tc.field, tc.value).Error; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := extractSelectedImageOCR(t.Context(), db, tc.tenant, tc.ref, picturePNG(t)); err == nil || len(requests) != 0 {
				t.Fatalf("invalid image selection: err=%v requests=%d", err, len(requests))
			}
			setup := schema.ParserSetup{"parse_method": "ovisocr3", "layout_recognizer": tc.ref}
			_, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "file.pdf", pdf, map[string]any{"tenant_id": tc.tenant}, map[string]schema.ParserSetup{"pdf": setup})
			if !handled || err == nil || len(requests) != 0 {
				t.Fatalf("handled=%v err=%v requests=%d", handled, err, len(requests))
			}
		})
	}
}
