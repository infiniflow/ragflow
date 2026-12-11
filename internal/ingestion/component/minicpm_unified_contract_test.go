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
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/parser/parser"

	"gorm.io/gorm"
)

// With the unified contract, parse_method names the MiniCPM-OCR engine and
// layout_recognizer names the concrete instance. The engine token must not be
// reinterpreted as a VLM model, and the instance must come from layout.
func TestDispatch_PDFMiniCPMOCR_EngineTokenUsesLayoutInstance(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/document-parse/jobs" {
			http.NotFound(w, r)
			return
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

	origSelector, origResolve := isMiniCPMOCRModelSelector, resolveModelConfig
	origRenderer, origVLMResolver := pdfVisionPageRenderer, pdfVisionModelResolver
	t.Cleanup(func() {
		isMiniCPMOCRModelSelector, resolveModelConfig = origSelector, origResolve
		pdfVisionPageRenderer, pdfVisionModelResolver = origRenderer, origVLMResolver
	})
	pdfVisionPageRenderer = func(_ []byte, _ [][]int) ([]pdfVisionPage, error) {
		return []pdfVisionPage{{PageNumber: 1, WidthPts: 100, HeightPts: 200, ImageURL: "data:image/png;base64,aaa"}}, nil
	}
	pdfVisionModelResolver = func(_ context.Context, _ *gorm.DB, _ string, modelID string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
		return nil, "", "", nil, fmt.Errorf("unexpected VLM resolution for %q: MiniCPM-OCR engine token must not enter the VLM path", modelID)
	}
	modelID := "5b6f1d0c8a2e4f3b9c7d1e2f3a4b5c6d"
	isMiniCPMOCRModelSelector = func(_ context.Context, _ *gorm.DB, tenantID, selector string) bool {
		return tenantID == "test-tenant" && selector == modelID
	}
	baseURL, apiKey := server.URL+"/v1", "minicpm-secret"
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "test-tenant" || modelType != entity.ModelTypeOCR || modelRef != modelID {
			return nil, "", "", nil, 0, fmt.Errorf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		driver := modelModule.NewMiniCPMOCRModel(nil, modelModule.URLSuffix{OCR: "document-parse/jobs"})
		return driver, "MiniCPM-OCR-1.0", modelID, &modelModule.APIConfig{ApiKey: &apiKey, BaseURL: &baseURL}, 0, nil
	}

	setups := defaultSetups()
	setups["pdf"]["parse_method"] = "minicpm-ocr"
	setups["pdf"]["layout_recognizer"] = modelID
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
}

func TestIsPDFParseMethodMiniCPMOCR(t *testing.T) {
	for _, value := range []string{"minicpm-ocr", "MiniCPM-OCR", "minicpm_ocr"} {
		if !parser.IsPDFParseMethod(value) {
			t.Errorf("MiniCPM-OCR engine token %q is not a PDF parse method", value)
		}
	}
}
