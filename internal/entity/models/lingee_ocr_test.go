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

package models

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestLingeeOCRProviderCatalog(t *testing.T) {
	saved := GetProviderManager()
	t.Cleanup(func() { setProviderManager(saved) })

	if err := InitProviderManager(providerConfDir(t)); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Lingee-OCR")
	if provider == nil {
		t.Fatal("Lingee-OCR provider is not available in the model provider catalog")
	}
	if provider.ModelDriver == nil || provider.ModelDriver.Name() != "lingee-ocr" {
		t.Fatalf("ModelDriver=%v, want lingee-ocr driver", provider.ModelDriver)
	}
	if len(provider.Models) != 1 || provider.Models[0].Name != "Lingee-OCR" || !provider.Models[0].ModelTypeMap["ocr"] {
		t.Fatalf("models=%+v, want one Lingee-OCR ocr model", provider.Models)
	}
	if provider.URLSuffix.OCR != "parse/sync" {
		t.Fatalf("url_suffix.ocr=%q, want parse/sync", provider.URLSuffix.OCR)
	}
}

func TestLingeeOCRSyncParse(t *testing.T) {
	withSSRFBypass(t)

	var sawMarkdown, sawJSON bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/parse/sync" {
			t.Errorf("unexpected request %s %s, want POST /v1/parse/sync", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if got := r.FormValue("api_key"); got != "lingee-test-key" {
			t.Errorf("api_key=%q, want configured key", got)
		}
		for _, format := range r.MultipartForm.Value["output_formats"] {
			switch strings.TrimSpace(format) {
			case "markdown":
				sawMarkdown = true
			case "json":
				sawJSON = true
			}
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(file)
		if header.Filename != "document.pdf" || string(data) != "%PDF-1.7 test" {
			t.Errorf("file=%q content=%q", header.Filename, data)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":0,"message":"success","warnings":["partial"],"data":{"task_id":"task-1","error":null,"result":{"file_name":"document.pdf","outputs":{"markdown":"# Lingee Title\n\nLingee body.","json":{"pages":[{"page_num":0,"page_size":{"w":1000,"h":1400},"blocks":[{"idx":0,"type":"Title","bbox":[10,20,500,80],"content":"Lingee Title","format":"text"},{"idx":1,"type":"Text","bbox":[10,100,900,200],"content":"Lingee body.","format":"text"}]}]}}},"metadata":{"page_num":1}}}`)
	}))
	defer server.Close()

	driver, err := NewModelFactory().CreateModelDriver(
		"Lingee-OCR",
		map[string]string{"default": server.URL + "/v1"},
		URLSuffix{OCR: "parse/sync"},
	)
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	modelName, apiKey := "Lingee-OCR", "lingee-test-key"
	response, err := driver.OCRFile(t.Context(), &modelName, []byte("%PDF-1.7 test"), nil, &APIConfig{ApiKey: &apiKey}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if response == nil || response.Text == nil || *response.Text != "# Lingee Title\n\nLingee body." {
		t.Fatalf("text=%v, want OXR markdown", response)
	}
	if len(response.Pages) != 1 || response.Pages[0].Index != 0 || response.Pages[0].Width != 1000 || response.Pages[0].Height != 1400 {
		t.Fatalf("pages=%+v, want one 1000x1400 page", response.Pages)
	}
	wantBlocks := []OCRBlock{
		{Text: "Lingee Title", Label: "title", BBox: []float64{10, 20, 500, 80}},
		{Text: "Lingee body.", Label: "text", BBox: []float64{10, 100, 900, 200}},
	}
	if !reflect.DeepEqual(response.Pages[0].Blocks, wantBlocks) {
		t.Fatalf("blocks=%+v, want %+v", response.Pages[0].Blocks, wantBlocks)
	}
	if len(response.Warnings) != 1 || response.Warnings[0] != "partial" {
		t.Fatalf("warnings=%v, want provider warnings", response.Warnings)
	}
	if !sawMarkdown || !sawJSON {
		t.Fatalf("requested output_formats markdown=%v json=%v, want both", sawMarkdown, sawJSON)
	}
}

func TestLingeeOCRSyncParseRejectsProviderError(t *testing.T) {
	withSSRFBypass(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":1137,"message":"Unable to decode document into valid page images.","warnings":[]}`)
	}))
	defer server.Close()

	driver, err := NewModelFactory().CreateModelDriver(
		"Lingee-OCR",
		map[string]string{"default": server.URL + "/v1"},
		URLSuffix{OCR: "parse/sync"},
	)
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	modelName := "Lingee-OCR"
	_, err = driver.OCRFile(t.Context(), &modelName, []byte("not a document"), nil, &APIConfig{}, nil, nil)
	if err == nil {
		t.Fatal("OCRFile error = nil, want provider failure")
	}
	if !strings.Contains(err.Error(), "1137") || !strings.Contains(err.Error(), "Unable to decode document") {
		t.Fatalf("OCRFile error = %q, want provider code and message", err)
	}
}
