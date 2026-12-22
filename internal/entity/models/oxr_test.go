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
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOXRProviderCatalogAndDriver(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "oxr.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("OXR")
	if provider == nil {
		t.Fatal("OXR provider not found")
	}
	if provider.URLSuffix.OCR != "parse/async" || provider.URLSuffix.Tasks != "parse/async_check" {
		t.Fatalf("URLSuffix = %+v, want parse/async and parse/async_check", provider.URLSuffix)
	}
	model, err := GetProviderManager().GetModelByName("OXR", "OXR-1.0")
	if err != nil {
		t.Fatalf("GetModelByName: %v", err)
	}
	if !model.ModelTypeMap["ocr"] {
		t.Fatalf("OXR-1.0 model types = %v, want ocr", model.ModelTypes)
	}
	if provider.ModelDriver == nil || provider.ModelDriver.Name() != "oxr" {
		t.Fatalf("ModelDriver = %#v, want name oxr", provider.ModelDriver)
	}
	instance := provider.ModelDriver.NewInstance(provider.URL)
	if instance == nil || instance.Name() != "oxr" {
		t.Fatalf("NewInstance = %#v, want oxr driver", instance)
	}

	var fields map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/parse/async":
			reader, err := r.MultipartReader()
			if err != nil {
				t.Errorf("MultipartReader: %v", err)
				return
			}
			fields = map[string]string{}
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
				fields[part.FormName()] = string(value)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"task_id":"oxr-task"}}`))
		case "/api/v1/parse/async_check":
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":"SUCCESS","result":{"outputs":{"json":{"pages":[{"page_num":0,"blocks":[{"type":"Title","content":"OXR model title"},{"type":"Page-footer","content":"footer"}]}]}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	baseURL := server.URL + "/api/v1"
	apiKey := "oxr-key"
	modelName := "OXR-1.0"
	response, err := instance.OCRFile(context.Background(), &modelName, []byte("%PDF-1.4\nmock"), nil, &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if fields["output_formats"] != "json" || fields["api_key"] != "oxr-key" {
		t.Fatalf("submit fields = %v, want json output and configured key", fields)
	}
	if _, ok := fields["element_formats"]; ok {
		t.Fatalf("element_formats = %q, want omitted for OXR", fields["element_formats"])
	}
	if response == nil || response.Text == nil {
		t.Fatal("OCRFile returned no text")
	}
	if !strings.Contains(*response.Text, "OXR model title") {
		t.Fatalf("OCRFile text = %q, want OXR model title", *response.Text)
	}
	if strings.Contains(*response.Text, "footer") {
		t.Fatalf("OCRFile text = %q, must omit Page-footer by default", *response.Text)
	}
}
