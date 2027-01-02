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
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

func setXinferenceVisionUID(t *testing.T, db *gorm.DB, modelID, uid string) {
	t.Helper()
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", modelID).Updates(map[string]any{
		"model_name": uid, "model_type": int(entity.ModelTypeImage2Text),
	}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestTeleOCRUIDUsesEnrolledCapability(t *testing.T) {
	db := seedImageOCRDB(t, "Xinference", "", "")
	setXinferenceVisionUID(t, db, "model-a", "TeleOCR")
	for _, selector := range []string{"model-a", "TeleOCR@a@Xinference"} {
		if got, err := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", selector); err != nil {
			t.Fatal(err)
		} else if got != "" {
			t.Errorf("vision-only model %q routed to %q", selector, got)
		}
	}
	// Instance b has no enrollment for this UID, so the catalog still applies.
	if got, err := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", "TeleOCR@b@Xinference"); err != nil {
		t.Fatal(err)
	} else if got != "Xinference" {
		t.Errorf("unregistered TeleOCR resolved to %q", got)
	}
	if got, err := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", "TeleOCR@missing@Xinference"); err != nil || got != "" {
		t.Errorf("unknown instance: got %q, err=%v", got, err)
	}
}

func TestTeleOCRDisabledEnrollment(t *testing.T) {
	withSSRFBypass(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	db := seedImageOCRDB(t, "Xinference", srv.URL, "")
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Updates(map[string]any{
		"model_name": "TeleOCR", "status": "inactive",
	}).Error; err != nil {
		t.Fatal(err)
	}
	setup := schema.ParserSetup{"parse_method": "TeleOCR@a@Xinference"}
	_, handled, err := dispatchPDFBackend(t.Context(), db, "example.pdf", makeTestPDF(1), "tenant-1", setup)
	if !handled || err == nil || !strings.Contains(err.Error(), "disabled") || calls.Load() != 0 {
		t.Fatalf("handled=%v error=%v requests=%d", handled, err, calls.Load())
	}

	// A separately enrolled vision capability can still serve the same UID.
	if err := db.Create(&entity.TenantModel{
		ID: "vision-a", ProviderID: "provider", InstanceID: "instance-a",
		ModelName: "TeleOCR", ModelType: int(entity.ModelTypeImage2Text), Status: "active",
	}).Error; err != nil {
		t.Fatal(err)
	}
	sel, err := resolveVisionBackend(t.Context(), db, "tenant-1", setup)
	if err != nil || sel == nil || sel.kind != visionGeneric {
		t.Fatalf("active vision enrollment: selection=%+v error=%v", sel, err)
	}
}

func TestTeleOCRModelIDLookupError(t *testing.T) {
	db := seedImageOCRDB(t, "Xinference", "", "")
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").
		Update("model_type", int(entity.ModelTypeOCR|entity.ModelTypeImage2Text)).Error; err != nil {
		t.Fatal(err)
	}
	lookupErr := errors.New("temporary tenant model lookup failure")
	var failed atomic.Bool
	if err := db.Callback().Query().Before("gorm:query").Register("fail_model_once", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*entity.TenantModel); ok && !failed.Swap(true) {
			tx.AddError(lookupErr)
		}
	}); err != nil {
		t.Fatal(err)
	}

	setup := schema.ParserSetup{"parse_method": "model-b"}
	if sel, err := resolveVisionBackend(t.Context(), db, "tenant-1", setup); !errors.Is(err, lookupErr) || sel != nil {
		t.Fatalf("selection=%+v error=%v, want original lookup error", sel, err)
	}
	sel, err := resolveVisionBackend(t.Context(), db, "tenant-1", setup)
	if err != nil || sel == nil || sel.kind != visionSelectedOCR || sel.provider != "Xinference" {
		t.Fatalf("retry selection=%+v error=%v", sel, err)
	}
}

func TestTeleOCRCapabilityLookupError(t *testing.T) {
	db := seedImageOCRDB(t, "Xinference", "", "")
	lookupErr := errors.New("enrollment lookup failed")
	if err := db.Callback().Query().Before("gorm:query").Register("fail_enrollment", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*[]*entity.TenantModel); ok {
			tx.AddError(lookupErr)
		}
	}); err != nil {
		t.Fatal(err)
	}
	setup := schema.ParserSetup{"parse_method": "local-docs@b@Xinference"}
	_, handled, err := dispatchPDFBackend(t.Context(), db, "example.pdf", makeTestPDF(1), "tenant-1", setup)
	if !handled || !errors.Is(err, lookupErr) {
		t.Fatalf("handled=%v error=%v, want original lookup error", handled, err)
	}
}

func teleOCRPageServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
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
		if img, err := png.DecodeConfig(f); err != nil {
			t.Errorf("page is not a PNG: %v", err)
		} else if img.Width <= img.Height {
			t.Errorf("expected landscape page 2, got %dx%d", img.Width, img.Height)
		}
		_ = json.NewEncoder(w).Encode("Selected page.")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func seedTeleOCRPageDB(t *testing.T, url string) *gorm.DB {
	t.Helper()
	db := seedImageOCRDB(t, "Xinference", "", url)
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("model_name", "local-docs").Error; err != nil {
		t.Fatal(err)
	}
	// The same UID on a different instance is a vision model.
	setXinferenceVisionUID(t, db, "model-a", "local-docs")
	return db
}

func assertTeleOCRSelectedPage(t *testing.T, db *gorm.DB, pdf []byte, selector string, calls *atomic.Int32) {
	t.Helper()
	setup := schema.ParserSetup{"parse_method": selector, "pages": []any{[]any{2, 2}}}
	sel, err := resolveVisionBackend(t.Context(), db, "tenant-1", setup)
	if err != nil {
		t.Fatal(err)
	}
	if sel == nil || sel.kind != visionSelectedOCR || sel.provider != "Xinference" {
		t.Fatalf("selection: %+v", sel)
	}
	res, handled, err := runVision(t.Context(), db, "example.pdf", pdf, "tenant-1", setup, sel)
	if err != nil || res.Err != nil || !handled || calls.Load() != 1 || len(res.JSON) != 1 {
		t.Fatalf("error=%v parser=%v handled=%v requests=%d items=%d", err, res.Err, handled, calls.Load(), len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	if item["page_number"] != 2 || item["text"] != "Selected page." {
		t.Fatalf("expected original page number and text, got %v", item)
	}
}

func TestTeleOCRSelectedPDFPage(t *testing.T) {
	withSSRFBypass(t)
	var calls atomic.Int32
	srv := teleOCRPageServer(t, &calls)
	db := seedTeleOCRPageDB(t, srv.URL)
	if got, err := defaultSelectedPDFOCRProvider(t.Context(), db, "tenant-1", "local-docs@a@Xinference"); err != nil {
		t.Fatal(err)
	} else if got != "" {
		t.Fatalf("vision model routed to %q", got)
	}
	// Make just the second page landscape, keeping the PDF offsets intact.
	pdf := bytes.Replace(makeTestPDF(3),
		[]byte("4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792]"),
		[]byte("4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 792 612]"), 1)
	for _, selector := range []string{"model-b", "local-docs@b@Xinference"} {
		t.Run(selector, func(t *testing.T) {
			calls.Store(0)
			assertTeleOCRSelectedPage(t, db, pdf, selector, &calls)
		})
	}
}
