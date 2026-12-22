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

package parser

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPDFParser_ParseWithResult_OXRIntegration(t *testing.T) {
	withSSRFBypass(t)
	var submitFields map[string]string
	var pollCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/parse/async":
			reader, err := r.MultipartReader()
			if err != nil {
				t.Errorf("MultipartReader: %v", err)
				return
			}
			submitFields = map[string]string{}
			for {
				part, err := reader.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Errorf("NextPart: %v", err)
					return
				}
				value, _ := io.ReadAll(part)
				submitFields[part.FormName()] = string(value)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"task_id":"oxr-task"}}`))
		case "/api/v1/parse/async_check":
			pollCount++
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":"SUCCESS","result":{"outputs":{"json":{"pages":[{"page_num":0,"page_size":{"w":512,"h":512},"blocks":[{"type":"Page-header","content":"running header"},{"type":"Title","content":"OXR Title"},{"type":"Text","content":"OXR body","bbox":[5,6,50,16]},{"type":"Table","content":"<table><tr><td>cell</td></tr></table>"},{"type":"Picture","content":""}]}]}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method": "oxr",
		"oxr_base_url": server.URL + "/api/v1",
		"oxr_api_key":  "oxr-secret",
	})
	res := pdf.ParseWithResult(t.Context(), "sample.pdf", makeTestPDF(t, 512, 512))
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if submitFields["output_formats"] != "json" {
		t.Fatalf("output_formats = %q, want json", submitFields["output_formats"])
	}
	if submitFields["api_key"] != "oxr-secret" {
		t.Fatalf("api_key = %q, want oxr-secret", submitFields["api_key"])
	}
	var featureConfig map[string]any
	if err := json.Unmarshal([]byte(submitFields["feature_config"]), &featureConfig); err != nil {
		t.Fatalf("feature_config = %q: %v", submitFields["feature_config"], err)
	}
	if _, ok := featureConfig["keep_header_footer"]; !ok || len(featureConfig) != 1 {
		t.Fatalf("feature_config = %v, want only keep_header_footer for OXR", featureConfig)
	}
	if _, ok := submitFields["element_formats"]; ok {
		t.Fatalf("element_formats = %q, want omitted for OXR defaults", submitFields["element_formats"])
	}
	if pollCount < 1 {
		t.Fatal("poll endpoint was not called")
	}
	var texts []string
	hasTable := false
	for _, item := range res.JSON {
		wire := item.ToMap()
		if text, _ := wire["text"].(string); text != "" {
			texts = append(texts, text)
		}
		if docType, _ := wire["doc_type_kwd"].(string); docType == "table" {
			hasTable = true
		}
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"OXR Title", "OXR body", "[Image]"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("parsed text = %q, want %q", joined, want)
		}
	}
	if !hasTable {
		t.Fatalf("parsed JSON = %#v, want a parsed table item", res.JSON)
	}
	if strings.Contains(joined, "running header") {
		t.Fatalf("parsed text = %q, must omit Page-header by default", joined)
	}
}
