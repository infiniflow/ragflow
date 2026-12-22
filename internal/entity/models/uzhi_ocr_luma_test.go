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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func loadUzhiOCRLumaProvider(t *testing.T) *Provider {
	t.Helper()
	previous := GetProviderManager()
	t.Cleanup(func() { setProviderManager(previous) })
	if err := InitProviderManager(providerConfDir(t)); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Uzhi-OCR-Luma")
	if provider == nil {
		t.Fatal("Uzhi-OCR-Luma provider is not exposed in the provider catalog")
	}
	model, err := GetProviderManager().GetModelByName("Uzhi-OCR-Luma", "uzhi-ocr-luma-3.1")
	if err != nil {
		t.Fatalf("Uzhi-OCR-Luma model is not exposed in the provider catalog: %v", err)
	}
	if !model.ModelTypeMap["ocr"] {
		t.Fatalf("uzhi-ocr-luma-3.1 model_types=%v, want ocr", model.ModelTypes)
	}
	return provider
}

func TestUzhiOCRLumaProviderConfig(t *testing.T) {
	provider := loadUzhiOCRLumaProvider(t)

	driver := provider.ModelDriver
	if driver == nil {
		t.Fatal("Uzhi-OCR-Luma provider has no model driver")
	}
	if driver.Name() != "uzhi-ocr-luma" {
		t.Fatalf("Name()=%q, want uzhi-ocr-luma", driver.Name())
	}
	if provider.URLSuffix.OCR != "parse" {
		t.Fatalf("url_suffix.ocr=%q, want parse", provider.URLSuffix.OCR)
	}
	instance := driver.NewInstance(map[string]string{"default": "http://other:18091"})
	if instance == nil || instance.Name() != "uzhi-ocr-luma" {
		t.Fatalf("NewInstance()=%v", instance)
	}
}

func TestUzhiOCRLumaOCRFileParsesPDFAndImagePages(t *testing.T) {
	provider := loadUzhiOCRLumaProvider(t)

	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/parse" {
			t.Errorf("%s %s, want POST /parse", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-key" {
			t.Errorf("Authorization=%q, want Bearer secret-key", got)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		content, _ := io.ReadAll(file)
		requests <- header.Filename + ":" + string(content)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":            "uzhi-ocr-luma-3.1",
			"pipeline_mode":    "adaptive_1p5",
			"num_pages":        2,
			"runtime_warnings": []string{"layout sidecar unavailable"},
			"pages": []map[string]any{
				{"page_idx": 1, "md_content": "Second page."},
				{"page_idx": 0, "md_content": "# First page\n\nBody text."},
			},
			"md_content": "# First page\n\nBody text.\n\n---\n\nSecond page.",
		})
	}))
	defer server.Close()

	driver := provider.ModelDriver.NewInstance(map[string]string{"default": server.URL})
	key, modelName := "secret-key", "uzhi-ocr-luma-3.1"
	apiConfig := &APIConfig{ApiKey: &key}

	response, err := driver.OCRFile(t.Context(), &modelName, []byte("%PDF-1.7 test"), nil, apiConfig, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile PDF: %v", err)
	}
	if got := string(<-requests); got != "document.pdf:%PDF-1.7 test" {
		t.Fatalf("upload=%q", got)
	}
	if response.Text == nil || *response.Text != "# First page\n\nBody text.\n\n---\n\nSecond page." {
		t.Fatalf("text=%v", response.Text)
	}
	if len(response.Pages) != 2 || response.Pages[0].Index != 0 || response.Pages[1].Index != 1 {
		t.Fatalf("pages=%+v", response.Pages)
	}
	if len(response.Pages[0].Blocks) != 1 || response.Pages[0].Blocks[0].Text != "# First page\n\nBody text." {
		t.Fatalf("first page blocks=%+v", response.Pages[0].Blocks)
	}
	if len(response.Warnings) != 1 || response.Warnings[0] != "layout sidecar unavailable" {
		t.Fatalf("warnings=%v", response.Warnings)
	}

	image := []byte("\x89PNG\r\n\x1a\nimage")
	response, err = driver.OCRFile(t.Context(), &modelName, image, nil, apiConfig, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile image: %v", err)
	}
	if got := string(<-requests); got != "document.png:"+string(image) {
		t.Fatalf("image upload=%q", got)
	}
	if response.Text == nil || !strings.Contains(*response.Text, "First page") {
		t.Fatalf("image text=%v", response.Text)
	}
}

func TestUzhiOCRLumaCheckConnection(t *testing.T) {
	provider := loadUzhiOCRLumaProvider(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/health" {
			t.Errorf("%s %s, want GET /health", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","service":"uzhi-ocr-luma","model":"uzhi-ocr-luma-3.1"}`)
	}))
	defer server.Close()

	driver := provider.ModelDriver.NewInstance(map[string]string{"default": server.URL})
	emptyKey := ""
	apiConfig := &APIConfig{ApiKey: &emptyKey}
	if err := driver.CheckConnection(t.Context(), apiConfig); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	verifier, ok := driver.(interface {
		VerifyOCRConnection(context.Context, *APIConfig) error
	})
	if !ok {
		t.Fatal("Uzhi-OCR-Luma driver does not implement VerifyOCRConnection")
	}
	if err := verifier.VerifyOCRConnection(t.Context(), apiConfig); err != nil {
		t.Fatalf("VerifyOCRConnection: %v", err)
	}
}

func TestUzhiOCRLumaOCRFileReportsHTTPError(t *testing.T) {
	provider := loadUzhiOCRLumaProvider(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"Uploaded file is empty."}`, http.StatusRequestEntityTooLarge)
	}))
	defer server.Close()

	driver := provider.ModelDriver.NewInstance(map[string]string{"default": server.URL})
	key := ""
	modelName := "uzhi-ocr-luma-3.1"
	_, err := driver.OCRFile(t.Context(), &modelName, []byte("%PDF-1.7"), nil, &APIConfig{ApiKey: &key}, nil, nil)
	if err == nil {
		t.Fatal("OCRFile succeeded on HTTP 413")
	}
	var statusErr *APIStatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("err=%v, want *APIStatusError status 413", err)
	}
	if !IsRequestRejected(err) {
		t.Fatalf("err=%v should be classified as a rejected request", err)
	}
}

func TestUzhiOCRLumaOCRFileRequiresContent(t *testing.T) {
	provider := loadUzhiOCRLumaProvider(t)
	key := ""
	driver := provider.ModelDriver.NewInstance(map[string]string{"default": "http://unused"})
	if _, err := driver.OCRFile(t.Context(), nil, nil, nil, &APIConfig{ApiKey: &key}, nil, nil); err == nil || !strings.Contains(err.Error(), "requires PDF or image content") {
		t.Fatalf("err=%v", err)
	}
}
