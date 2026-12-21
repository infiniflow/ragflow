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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"

	"gorm.io/gorm"
)

func TestDispatch_PDFLingeeOCR(t *testing.T) {
	withSSRFBypass(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/parse/sync" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if got := r.FormValue("api_key"); got != "lingee-secret" {
			t.Errorf("api_key=%q, want configured key", got)
		}
		_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"task_id":"task-1","result":{"file_name":"sample.pdf","outputs":{"markdown":"# Lingee Title\n\nLingee body.","json":{"pages":[{"page_num":0,"page_size":{"w":600,"h":800},"blocks":[{"idx":0,"type":"Title","bbox":[30,30,300,80],"content":"Lingee Title","format":"text"},{"idx":1,"type":"Text","bbox":[30,100,550,180],"content":"Lingee body.","format":"text"}]}]}}},"metadata":{"page_num":1}}}`)
	}))
	defer server.Close()

	origSelector, origResolve := selectedPDFOCRProvider, resolveModelConfig
	t.Cleanup(func() { selectedPDFOCRProvider, resolveModelConfig = origSelector, origResolve })
	modelID := "8a7b6c5d4e3f4a2b9c1d0e2f3a4b5c6d"
	selectedPDFOCRProvider = func(ctx context.Context, db *gorm.DB, tenantID, selector string) string {
		if tenantID == "test-tenant" && selector == modelID {
			return "Lingee-OCR"
		}
		return origSelector(ctx, db, tenantID, selector)
	}
	baseURL, apiKey := server.URL+"/v1", "lingee-secret"
	resolveModelConfig = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "test-tenant" || modelType != entity.ModelTypeOCR || modelRef != modelID {
			return nil, "", "", nil, 0, fmt.Errorf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		driver, err := modelModule.NewModelFactory().CreateModelDriver(
			"Lingee-OCR",
			map[string]string{"default": baseURL},
			modelModule.URLSuffix{OCR: "parse/sync"},
		)
		if err != nil {
			return nil, "", "", nil, 0, err
		}
		return driver, "Lingee-OCR", "", &modelModule.APIConfig{ApiKey: &apiKey, BaseURL: &baseURL}, 0, nil
	}

	setups := defaultSetups()
	setups["pdf"]["parse_method"] = modelID
	c := &ParserComponent{setups: setups}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"binary":    makeTestPDF(1),
		"file_type": "pdf",
		"name":      "sample.pdf",
		"tenant_id": "test-tenant",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	requireJSONText(t, out, "Lingee Title")
	requireJSONText(t, out, "Lingee body.")
}
