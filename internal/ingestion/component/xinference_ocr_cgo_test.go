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
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
)

func TestTeleOCRUIDUsesEnrolledCapability(t *testing.T) {
	db := seedImageOCRDB(t, "Xinference", "", "")
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Updates(map[string]any{
		"model_name": "TeleOCR", "model_type": int(entity.ModelTypeImage2Text),
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{"model-a", "TeleOCR@a@Xinference"} {
		if got := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", selector); got != "" {
			t.Errorf("vision-only model %q routed to %q", selector, got)
		}
	}
	// Instance b has no enrollment for this UID, so the catalog still applies.
	if got := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", "TeleOCR@b@Xinference"); got != "Xinference" {
		t.Errorf("unregistered TeleOCR resolved to %q", got)
	}
}

func TestTeleOCRSelectedPDFPage(t *testing.T) {
	withSSRFBypass(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/images/ocr" || r.FormValue("model") != "local-docs" || r.Header.Get("Authorization") != "Bearer fixture-key-b" {
			t.Errorf("unexpected OCR request: %s model %q", r.URL.Path, r.FormValue("model"))
		}
		f, _, err := r.FormFile("image")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		if _, err := png.DecodeConfig(f); err != nil {
			t.Errorf("page is not a PNG: %v", err)
		}
		_ = json.NewEncoder(w).Encode("Selected page.")
	}))
	defer srv.Close()
	db := seedImageOCRDB(t, "Xinference", "", srv.URL)
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("model_name", "local-docs").Error; err != nil {
		t.Fatal(err)
	}
	// The same UID on a different instance is a vision model, not an OCR endpoint.
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Updates(map[string]any{
		"model_name": "local-docs", "model_type": int(entity.ModelTypeImage2Text),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if got := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", "local-docs@a@Xinference"); got != "" {
		t.Fatalf("vision model routed to %q", got)
	}
	for _, selector := range []string{"model-b", "local-docs@b@Xinference"} {
		t.Run(selector, func(t *testing.T) {
			calls.Store(0)
			setup := schema.ParserSetup{"parse_method": selector, "pages": []any{[]any{2, 2}}}
			sel := resolveVisionBackend(t.Context(), db, "tenant-1", setup)
			if sel == nil || sel.kind != visionSelectedOCR || sel.provider != "Xinference" {
				t.Fatalf("selection: %+v", sel)
			}
			res, handled, err := runVision(t.Context(), db, "example.pdf", makeTestPDF(3), "tenant-1", setup, sel)
			if err != nil || res.Err != nil || !handled || calls.Load() != 1 || len(res.JSON) != 1 {
				t.Fatalf("error=%v parser=%v handled=%v requests=%d items=%d", err, res.Err, handled, calls.Load(), len(res.JSON))
			}
			item := res.JSON[0].ToMap()
			if item["page_number"] != 2 || item["text"] != "Selected page." {
				t.Fatalf("expected original page number and text, got %v", item)
			}
		})
	}
}
