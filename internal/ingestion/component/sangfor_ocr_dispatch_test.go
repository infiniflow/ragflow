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
	"ragflow/internal/utility"
)

func TestSangforOCRPDFSelectedModel(t *testing.T) {
	db, composite, _ := tenantPDFParserFixture(t, "Sangfor-OCR")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key-b" {
			t.Errorf("unexpected endpoint or authentication: %s", r.URL.Path)
		}
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.Model != "Sangfor-OCR-model" {
			t.Errorf("model=%q, want Sangfor-OCR-model", req.Model)
		}
		var imageURL, prompt string
		for _, message := range req.Messages {
			if len(message.Content) == 0 || message.Content[0] != '[' {
				continue
			}
			var contentParts []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Image struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if err := json.Unmarshal(message.Content, &contentParts); err != nil {
				t.Error(err)
				continue
			}
			for _, content := range contentParts {
				switch content.Type {
				case "image_url":
					imageURL = content.Image.URL
				case "text":
					prompt = content.Text
				}
			}
		}
		if !strings.HasPrefix(imageURL, "data:image/png;base64,") || prompt != "\nText Recognition:" {
			t.Errorf("image_url prefix or prompt missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"# Parsed\n\nMass is \\(mc^2\\).\n\n<fcel>A<fcel>B<nl>"}}]}`))
	}))
	defer server.Close()
	extra, _ := json.Marshal(map[string]string{"base_url": server.URL + "/v1"})
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("extra", string(extra)).Error; err != nil {
		t.Fatal(err)
	}

	setup := schema.ParserSetup{
		"parse_method":      "sangfor-ocr",
		"layout_recognizer": composite,
	}
	res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "fixture.pdf", makeTestPDF(1), map[string]any{"tenant_id": "tenant-1"}, map[string]schema.ParserSetup{"pdf": setup})
	if err != nil || !handled || res.Err != nil {
		t.Fatalf("handled=%v, err=%v, result=%v", handled, err, res.Err)
	}
	var heading, formula, table bool
	for _, item := range res.JSON {
		fields := item.ToMap()
		if fields["page_number"] != 1 {
			t.Errorf("wrong source page: %v", fields)
		}
		text, _ := fields["text"].(string)
		heading = heading || strings.Contains(text, "Parsed")
		formula = formula || strings.Contains(text, "mc^2")
		if td, ok := fields["table"].(*entity.TableData); ok && td != nil {
			table = len(td.Grid) == 1 && len(td.Grid[0]) == 2 && td.Grid[0][0].Text == "A" && td.Grid[0][1].Text == "B"
		}
	}
	if !heading || !formula || !table {
		t.Fatalf("missing parsed content: heading=%v formula=%v table=%v items=%+v", heading, formula, table, res.JSON)
	}
	if calls.Load() != 1 {
		t.Fatalf("sent %d requests, want 1", calls.Load())
	}
}
