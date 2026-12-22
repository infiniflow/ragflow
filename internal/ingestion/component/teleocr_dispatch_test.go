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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

func TestTeleOCRPDFDispatch(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer teleocr-secret" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if body.Model != "StarDoc-AI/TeleOCR" {
			t.Errorf("model=%q", body.Model)
		}
		prompt := ""
		for _, message := range body.Messages {
			for _, part := range message.Content {
				if part.Type == "text" {
					prompt = part.Text
				}
			}
		}
		var content string
		switch {
		case strings.Contains(prompt, "Analyze the image layout"):
			content = "<box:100 100 900 200><label:title><up>\n<box:100 250 900 800><label:table><up>"
		case strings.Contains(prompt, "table in OTSL format"):
			content = "<fcel>A<fcel>B<nl><fcel>1<fcel>2<nl>"
		default:
			content = "TeleOCR Title"
		}
		quoted, _ := json.Marshal(content)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%s},"finish_reason":"stop"}]}`, quoted)
	}))
	defer server.Close()

	selector := "StarDoc-AI/TeleOCR@default@TeleOCR"
	if got := defaultSelectedPDFOCRProvider(t.Context(), nil, "tenant-1", selector); got != "TeleOCR" {
		t.Fatalf("defaultSelectedPDFOCRProvider(%q) = %q, want TeleOCR", selector, got)
	}

	originalResolve := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = originalResolve })
	baseURL, apiKey := server.URL+"/v1", "teleocr-secret"
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "tenant-1" || modelType != entity.ModelTypeOCR || modelRef != selector {
			return nil, "", "", nil, 0, fmt.Errorf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		driver, err := modelModule.NewModelFactory().CreateModelDriver("TeleOCR", nil, modelModule.URLSuffix{Chat: "chat/completions", Models: "models"})
		if err != nil {
			return nil, "", "", nil, 0, err
		}
		return driver, "StarDoc-AI/TeleOCR", "model-id", &modelModule.APIConfig{ApiKey: &apiKey, BaseURL: &baseURL}, 0, nil
	}

	setups := map[string]schema.ParserSetup{"pdf": {"parse_method": selector}}
	res, handled, err := maybeDispatchPDFVision(t.Context(), nil, utility.FileTypePDF, "fixture.pdf", makeTestPDF(1),
		map[string]any{"tenant_id": "tenant-1"}, setups)
	if err != nil || !handled || res.Err != nil {
		t.Fatalf("handled=%v err=%v result.Err=%v", handled, err, res.Err)
	}
	var heading, table bool
	for _, item := range res.JSON {
		fields := item.ToMap()
		text, _ := fields["text"].(string)
		if strings.Contains(text, "TeleOCR Title") && fields["layout"] == "heading" {
			heading = true
		}
		if td, ok := fields["table"].(*entity.TableData); ok && td != nil && len(td.Grid) == 2 && td.Grid[0][0].Text == "A" && td.Grid[1][1].Text == "2" {
			table = true
		}
	}
	if !heading || !table {
		t.Fatalf("heading=%v table=%v items=%v", heading, table, res.JSON)
	}
}
