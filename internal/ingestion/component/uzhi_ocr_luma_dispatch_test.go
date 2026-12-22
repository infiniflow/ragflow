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

package component

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func loadUzhiOCRLumaCatalogDriver(t *testing.T) modelModule.ModelDriver {
	t.Helper()
	provider := dao.GetModelProviderManager().FindProvider("Uzhi-OCR-Luma")
	if provider == nil {
		t.Fatal("Uzhi-OCR-Luma provider is not exposed in the provider catalog")
	}
	if provider.ModelDriver == nil {
		t.Fatal("Uzhi-OCR-Luma provider has no model driver")
	}
	return provider.ModelDriver
}

func TestSelectedPDFOCRProviderUzhiOCRLuma(t *testing.T) {
	for _, selector := range []string{
		"uzhi-ocr-luma-3.1@default@Uzhi-OCR-Luma",
		"uzhi-ocr-luma-3.1@Uzhi-OCR-Luma",
	} {
		if got := defaultSelectedPDFOCRProvider(t.Context(), nil, "tenant", selector); got != "Uzhi-OCR-Luma" {
			t.Errorf("selector %q: got %q, want Uzhi-OCR-Luma", selector, got)
		}
	}
}

// A composite Uzhi-OCR-Luma model selected as the PDF parser posts the PDF to
// /parse and indexes the returned per-page Markdown.
func TestDispatch_PDFUzhiOCRLuma(t *testing.T) {
	catalogDriver := loadUzhiOCRLumaCatalogDriver(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/parse" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		if header.Filename != "document.pdf" {
			t.Errorf("filename=%q, want document.pdf", header.Filename)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"num_pages":  1,
			"pages":      []map[string]any{{"page_idx": 0, "md_content": "# Uzhi Title\n\nUzhi body."}},
			"md_content": "# Uzhi Title\n\nUzhi body.",
		})
	}))
	defer server.Close()

	origResolve := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = origResolve })
	const selector = "uzhi-ocr-luma-3.1@default@Uzhi-OCR-Luma"
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "test-tenant" || modelType != entity.ModelTypeOCR || modelRef != selector {
			return nil, "", "", nil, 0, fmt.Errorf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		baseURL, key := server.URL, ""
		driver := catalogDriver.NewInstance(map[string]string{"default": server.URL})
		return driver, "uzhi-ocr-luma-3.1", "", &modelModule.APIConfig{ApiKey: &key, BaseURL: &baseURL}, 0, nil
	}

	setups := defaultSetups()
	setups["pdf"]["parse_method"] = selector
	c := &ParserComponent{setups: setups}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"binary":    []byte("%PDF-1.4"),
		"file_type": "pdf",
		"name":      "sample.pdf",
		"tenant_id": "test-tenant",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	requireJSONText(t, out, "Uzhi Title")
	requireJSONText(t, out, "Uzhi body.")
}

// The image OCR path resolves the driver through its ImageOCREndpointResolver
// capability and OCRFile returns the Markdown text from /parse.
func TestImageOCRUzhiOCRLumaSupported(t *testing.T) {
	loadUzhiOCRLumaCatalogDriver(t)
	withSSRFBypass(t)

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Method != http.MethodPost || r.URL.Path != "/parse" {
			t.Errorf("%s %s, want POST /parse", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"num_pages":1,"pages":[{"page_idx":0,"md_content":"Uzhi image text."}],"md_content":"Uzhi image text."}`))
	}))
	defer srv.Close()

	db := seedImageOCRDB(t, "Uzhi-OCR-Luma", srv.URL, srv.URL)
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").
		Updates(map[string]any{"model_name": "uzhi-ocr-luma-3.1"}).Error; err != nil {
		t.Fatal(err)
	}
	setups := imageSwitchSetups(t, true)
	setups["image"]["parse_method"] = "paddleocr"
	setups["image"]["layout_recognizer"] = "model-b"
	res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), db, utility.FileTypeVISUAL,
		"invoice.png", picturePNG(t), map[string]any{"tenant_id": "tenant-1"}, setups, false, visionSettings{})
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v (hits=%d)", handled, err, hits)
	}
	if hits != 1 {
		t.Fatalf("selected OCR driver hits=%d, want 1", hits)
	}
	if len(res.JSON) == 0 {
		t.Fatalf("result=%+v", res)
	}
	if got, _ := res.JSON[0].ToMap()["text"].(string); strings.TrimSpace(got) != "Uzhi image text." {
		t.Fatalf("OCR text=%q, want %q", got, "Uzhi image text.")
	}
}
