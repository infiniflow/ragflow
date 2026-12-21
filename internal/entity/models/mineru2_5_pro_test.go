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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMinerU25ProRadeonProviderAndOCRFile(t *testing.T) {
	withSSRFBypass(t)

	dir, restore := setupProviderTestDir(t, "radeon_cloud.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	pm := GetProviderManager()
	provider := pm.FindProvider("Radeon Cloud")
	if provider == nil {
		t.Fatal("Radeon Cloud provider not found")
	}
	if provider.URLSuffix.OCR != "ocr" {
		t.Fatalf("Radeon Cloud OCR suffix = %q, want ocr", provider.URLSuffix.OCR)
	}
	modelInfo, err := pm.GetModelByName("Radeon Cloud", "MinerU2.5-Pro")
	if err != nil {
		t.Fatalf("GetModelByName: %v", err)
	}
	if !modelInfo.ModelTypeMap["ocr"] {
		t.Fatalf("MinerU2.5-Pro model types = %v, want ocr", modelInfo.ModelTypes)
	}

	var auth, modelName string
	var document map[string]any
	var pages any
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/ocr" {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		modelName, _ = payload["model"].(string)
		document, _ = payload["document"].(map[string]any)
		pages = payload["pages"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pages":[{"index":0,"markdown":"# Invoice\n\nTotal: 42"},{"index":1,"markdown":"Page two"}],"model":"MinerU2.5-Pro"}`))
	}))
	defer server.Close()

	driver, ok := provider.ModelDriver.(*RadeonCloudModel)
	if !ok {
		t.Fatalf("Radeon Cloud ModelDriver = %T, want *RadeonCloudModel", provider.ModelDriver)
	}
	apiKey, baseURL := "sk-radeon-test", server.URL+"/v1"
	model := "MinerU2.5-Pro"
	response, err := driver.OCRFile(t.Context(), &model, []byte("%PDF-1.4 mock"), nil,
		&APIConfig{ApiKey: &apiKey, BaseURL: &baseURL}, &OCRConfig{Pages: [][]int{{1, 2}}}, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if auth != "Bearer sk-radeon-test" {
		t.Errorf("Authorization = %q", auth)
	}
	if modelName != "MinerU2.5-Pro" {
		t.Errorf("model = %q, want MinerU2.5-Pro", modelName)
	}
	if document["type"] != "document_url" {
		t.Errorf("document.type = %v, want document_url", document["type"])
	}
	if url, _ := document["document_url"].(string); !strings.HasPrefix(url, "data:application/pdf;base64,") {
		t.Errorf("document_url = %.60q, want PDF data URL", url)
	}
	if gotPages, ok := pages.([]any); !ok || len(gotPages) != 2 || gotPages[0] != float64(0) || gotPages[1] != float64(1) {
		t.Errorf("pages = %v, want [0 1]", pages)
	}
	if payload["include_image_base64"] != false {
		t.Errorf("include_image_base64 = %v, want false", payload["include_image_base64"])
	}
	if response == nil || response.Text == nil || *response.Text != "# Invoice\n\nTotal: 42\n\nPage two" {
		t.Fatalf("OCRFile response = %#v", response)
	}
	if len(response.Pages) != 2 || response.Pages[0].Index != 0 || response.Pages[1].Index != 1 {
		t.Fatalf("OCRFile pages = %#v, want indexes 0 and 1", response.Pages)
	}
	resolver, ok := any(driver).(ImageOCREndpointResolver)
	if !ok {
		t.Fatal("Radeon Cloud driver does not support image OCR")
	}
	endpoint, err := resolver.ResolveImageOCREndpoint(&APIConfig{ApiKey: &apiKey, BaseURL: &baseURL})
	if err != nil || endpoint != baseURL {
		t.Fatalf("ResolveImageOCREndpoint = %q, %v; want %q", endpoint, err, baseURL)
	}
}

func TestMinerU25ProLocalMinerUProvider(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "mineru_local.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	pm := GetProviderManager()
	modelInfo, err := pm.GetModelByName("MinerU", "MinerU2.5-Pro")
	if err != nil {
		t.Fatalf("GetModelByName: %v", err)
	}
	if !modelInfo.ModelTypeMap["ocr"] {
		t.Fatalf("MinerU2.5-Pro model types = %v, want ocr", modelInfo.ModelTypes)
	}

	var gotBackend, gotServerURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_, _ = w.Write([]byte(`{"status":"ok","version":"4.0.12"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/file_parse":
			reader, err := r.MultipartReader()
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			for {
				part, err := reader.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				switch part.FormName() {
				case "backend":
					body, _ := io.ReadAll(part)
					gotBackend = string(body)
				case "server_url":
					body, _ := io.ReadAll(part)
					gotServerURL = string(body)
				}
			}
			_, _ = w.Write([]byte(`{"data":{"task_id":"task-pro"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	driver := NewMinerLocalUModel(map[string]string{"default": server.URL}, URLSuffix{DocumentParse: "file_parse", Task: "tasks"})
	apiKey := `{"mineru_backend":"vlm-http-client","mineru_server_url":"http://vllm:30000"}`
	apiConfig := &APIConfig{BaseURL: &server.URL, ApiKey: &apiKey}
	models, err := driver.ListModels(t.Context(), apiConfig)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	found := false
	for _, model := range models {
		if model.Name == "MinerU2.5-Pro" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ListModels = %+v, want MinerU2.5-Pro", models)
	}

	model := "MinerU2.5-Pro"
	if _, err := driver.ParseFile(t.Context(), &model, []byte("%PDF-1.4 mock"), nil, apiConfig, &ParseFileConfig{}, nil); err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if gotBackend != "vlm-http-client" || gotServerURL != "http://vllm:30000" {
		t.Fatalf("backend = %q, server_url = %q; want vlm-http-client and http://vllm:30000", gotBackend, gotServerURL)
	}
}
