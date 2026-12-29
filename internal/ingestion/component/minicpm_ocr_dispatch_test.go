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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"

	"gorm.io/gorm"
)

// A tenant model UUID picked as the PDF parser runs a MiniCPM-OCR job and
// yields structured PDF items instead of falling through to the image2text
// VLM path. The model is found the way that path finds its own: parse_method
// first, then layout_recognizer.
func TestDispatch_PDFMiniCPMOCR_ModelUUID(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/document-parse/jobs" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer minicpm-secret" {
			t.Errorf("Authorization=%q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"ocr_1","status":"Success","pages":[{"metadata":{"page_index":0},` +
			`"choices":[{"message":{"content":"# MiniCPM Title\n\nMiniCPM body."}}],` +
			`"ocr":{"image_width":1240,"image_height":1754,"blocks":[` +
			`{"order":0,"label":"doc_title","bbox":[100,80,800,150],"content":"MiniCPM Title","status":"ok"},` +
			`{"order":1,"label":"text","bbox":[100,200,1000,260],"content":"MiniCPM body.","status":"ok"}]}}]}`))
	}))
	defer server.Close()

	origSelector, origResolve := selectedPDFOCRProvider, resolveModelConfig
	t.Cleanup(func() { selectedPDFOCRProvider, resolveModelConfig = origSelector, origResolve })
	modelID := "5b6f1d0c8a2e4f3b9c7d1e2f3a4b5c6d"
	selectedPDFOCRProvider = func(_ context.Context, _ *gorm.DB, tenantID, selector string) (string, error) {
		if tenantID == "test-tenant" && selector == modelID {
			return "MiniCPM-OCR", nil
		}
		return "", nil
	}
	baseURL, apiKey := server.URL+"/v1", "minicpm-secret"
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "test-tenant" || modelType != entity.ModelTypeOCR || modelRef != modelID {
			return nil, "", "", nil, 0, fmt.Errorf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		driver := modelModule.NewMiniCPMOCRModel(nil, modelModule.URLSuffix{OCR: "document-parse/jobs"})
		return driver, "MiniCPM-OCR-1.0", "", &modelModule.APIConfig{ApiKey: &apiKey, BaseURL: &baseURL}, 0, nil
	}

	for name, pdf := range map[string]map[string]string{
		"parse_method":      {"parse_method": modelID},
		"layout_recognizer": {"parse_method": "plain_text", "layout_recognizer": modelID},
		"parse_method beside a built-in layout_recognizer":    {"parse_method": modelID, "layout_recognizer": "deepdoc"},
		"parse_method beside another layout_recognizer model": {"parse_method": modelID, "layout_recognizer": "0f9e8d7c6b5a49382716051423324150"},
	} {
		t.Run(name, func(t *testing.T) {
			setups := defaultSetups()
			for field, value := range pdf {
				setups["pdf"][field] = value
			}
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
			requireJSONText(t, out, "MiniCPM Title")
			requireJSONText(t, out, "MiniCPM body.")
		})
	}
}

func TestSelectedPDFOCRProvider(t *testing.T) {
	for _, tc := range []struct {
		selector string
		want     string
	}{
		{"MiniCPM-OCR-1.0@default@MiniCPM-OCR", "MiniCPM-OCR"},
		{"MiniCPM-OCR-1.0@MiniCPM-OCR", "MiniCPM-OCR"},
		{"ndi-parse-low@default@Nace", "Nace"},
		{"ndi-parse-high@Nace", "Nace"},
		{"TeleOCR@local@Xinference", "Xinference"},
		{"qwen-vl@Xinference", ""},
		{"PaddleOCR-VL-1.6@default@PaddleOCR", ""},
		{"SeerRay-Lab/Xiaomi-OCR-0@local@XiaomiOCR", "XiaomiOCR"},
		{"SeerRay-Lab/Xiaomi-OCR-0@XiaomiOCR", "XiaomiOCR"},
		// A bare model UUID is resolved within the tenant, which needs a database.
		{"5b6f1d0c8a2e4f3b9c7d1e2f3a4b5c6d", ""},
	} {
		if got, err := defaultSelectedPDFOCRProvider(t.Context(), nil, "tenant", tc.selector); err != nil {
			t.Fatal(err)
		} else if got != tc.want {
			t.Errorf("selector %q: got %v, want %v", tc.selector, got, tc.want)
		}
	}
}

func TestDispatchMiniCPMOCRPDFRejectsOtherDrivers(t *testing.T) {
	original := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = original })
	resolveModelConfig = func(context.Context, *gorm.DB, string, entity.ModelType, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return &paddleOCRFakeDriver{}, "PaddleOCR-VL-1.6", "", &modelModule.APIConfig{}, 0, nil
	}
	_, err := dispatchSelectedOCRPDF(t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "tenant", "PaddleOCR-VL-1.6@default@PaddleOCR", "MiniCPM-OCR", nil)
	if err == nil || !strings.Contains(err.Error(), "requires a MiniCPM-OCR OCR model") {
		t.Fatalf("err=%v", err)
	}
	if _, err = dispatchSelectedOCRPDF(t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "", "model", "MiniCPM-OCR", nil); err == nil || !strings.Contains(err.Error(), "requires tenant_id") {
		t.Fatalf("missing tenant err=%v", err)
	}
}
