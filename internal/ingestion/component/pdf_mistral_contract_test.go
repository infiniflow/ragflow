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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"

	"gorm.io/gorm"
)

// Under the unified contract parse_method names the Mistral OCR engine and
// layout_recognizer carries the instance. Selecting the engine token plus a
// model instance must run Mistral OCR on that instance rather than sending the
// engine token to the image2text VLM path.
func TestDispatch_PDFMistralOCR_SelectorContract(t *testing.T) {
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

	const instanceID = "0123456789abcdef0123456789abcdef"
	const tenantID = "test-tenant"
	for _, provider := range []string{"Mistral OCR", "Mistral"} {
		t.Run(provider, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })
			if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
				t.Fatal(err)
			}
			for _, row := range []any{
				&entity.TenantModelProvider{ID: "provider", ProviderName: provider, UserID: tenantID, TenantID: tenantID},
				&entity.TenantModelInstance{ID: "instance", ProviderID: "provider", InstanceName: "b", APIKey: "mistral-secret", Status: "active", Extra: `{"base_url":"` + server.URL + `"}`},
				&entity.TenantModel{ID: instanceID, ProviderID: "provider", InstanceID: "instance", ModelName: "mistral-ocr-latest", ModelType: int(entity.ModelTypeOCR), Status: "active"},
			} {
				if err := db.Create(row).Error; err != nil {
					t.Fatalf("seed %T: %v", row, err)
				}
			}

			selector := "mistral-ocr-latest@b@" + provider
			for _, tc := range []struct {
				name   string
				method string
				layout string
			}{
				{name: "engine token with model ID", method: "mistral", layout: instanceID},
				{name: "engine alias with composite", method: "mistral ocr", layout: selector},
				{name: "legacy Mistral method wins over a Nace layout", method: selector, layout: "ndi@a@Nace"},
				{name: "legacy Mistral model ID wins over a Nace layout", method: instanceID, layout: "ndi@a@Nace"},
				{name: "empty layout auto-selects tenant model", method: "mistral"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					setups := defaultSetups()
					setups["pdf"]["parse_method"] = tc.method
					setups["pdf"]["layout_recognizer"] = tc.layout
					c := &ParserComponent{setups: setups}
					out, err := c.Invoke(t.Context(), db, map[string]any{
						"binary":    data,
						"file_type": "pdf",
						"name":      "sample.pdf",
						"tenant_id": tenantID,
					})
					if err != nil {
						t.Fatalf("Invoke: %v", err)
					}
					requireJSONText(t, out, "Mistral Heading")
					requireJSONText(t, out, "Mistral body.")
				})
			}
		})
	}

	mu.Lock()
	defer mu.Unlock()
	if len(modelsSeen) != 10 {
		t.Fatalf("OCR requests = %d, want 10: %v", len(modelsSeen), modelsSeen)
	}
	for _, model := range modelsSeen {
		if model != "mistral-ocr-latest" {
			t.Errorf("OCR model = %q, want mistral-ocr-latest", model)
		}
	}
}
