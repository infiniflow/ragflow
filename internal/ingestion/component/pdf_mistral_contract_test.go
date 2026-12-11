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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"

	"gorm.io/gorm"
)

// Under the unified contract parse_method names the Mistral OCR engine and
// layout_recognizer carries the instance. Selecting the engine token plus a
// model instance must run Mistral OCR on that instance rather than sending the
// engine token to the image2text VLM path.
func TestDispatch_PDFMistralOCR_EngineTokenUsesLayoutInstance(t *testing.T) {
	withSSRFBypass(t)
	data, err := os.ReadFile("../../parser/parser/testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var modelsSeen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/ocr" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer mistral-secret" {
			t.Errorf("Authorization = %q, want selected instance key", got)
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode OCR request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		modelsSeen = append(modelsSeen, body.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"pages":[{"index":0,"markdown":"# Mistral Heading\n\nMistral body."}]}`)
	}))
	defer server.Close()

	origResolve := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = origResolve })
	instanceID := "0123456789abcdef0123456789abcdef"
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "test-tenant" || modelType != entity.ModelTypeOCR || modelRef != instanceID {
			return nil, "", "", nil, 0, fmt.Errorf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		baseURL, apiKey := server.URL, "mistral-secret"
		driver := modelModule.NewMistralModel(nil, modelModule.URLSuffix{OCR: "v1/ocr"})
		return driver, "mistral-ocr-latest", instanceID, &modelModule.APIConfig{ApiKey: &apiKey, BaseURL: &baseURL}, 0, nil
	}

	for _, tc := range []struct {
		name   string
		method string
	}{
		{name: "engine token", method: "mistral"},
		{name: "engine token alias", method: "mistral ocr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setups := defaultSetups()
			setups["pdf"]["parse_method"] = tc.method
			setups["pdf"]["layout_recognizer"] = instanceID
			c := &ParserComponent{setups: setups}
			out, err := c.Invoke(t.Context(), nil, map[string]any{
				"binary":    data,
				"file_type": "pdf",
				"name":      "sample.pdf",
				"tenant_id": "test-tenant",
			})
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			requireJSONText(t, out, "Mistral Heading")
			requireJSONText(t, out, "Mistral body.")
		})
	}

	mu.Lock()
	defer mu.Unlock()
	if len(modelsSeen) != 2 {
		t.Fatalf("OCR requests = %d, want 2: %v", len(modelsSeen), modelsSeen)
	}
	for _, model := range modelsSeen {
		if model != "mistral-ocr-latest" {
			t.Errorf("OCR model = %q, want mistral-ocr-latest", model)
		}
	}
}
