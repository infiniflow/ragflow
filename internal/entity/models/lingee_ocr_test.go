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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func lingeeSuccessResponse(markdown string) string {
	body, _ := json.Marshal(map[string]any{
		"code":     0,
		"message":  "任务成功",
		"warnings": []string{},
		"data": map[string]any{
			"task_id": "task-1",
			"error":   nil,
			"result": map[string]any{
				"file_name": "document.pdf",
				"outputs":   map[string]any{"markdown": markdown},
			},
			"metadata": map[string]any{"page_num": 1, "file_type": ".pdf"},
		},
	})
	return string(body)
}

func TestLingeeOCRFactoryAndCatalog(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Lingee-OCR", nil, URLSuffix{OCR: "parse/sync"})
	if err != nil {
		t.Fatal(err)
	}
	for _, instance := range []ModelDriver{driver, driver.NewInstance(nil)} {
		if instance.Name() != "lingee-ocr" {
			t.Fatalf("Lingee-OCR resolved to %T (%q), want lingee-ocr", instance, instance.Name())
		}
		if _, ok := instance.(ImageOCREndpointResolver); !ok {
			t.Fatalf("%T cannot resolve a configured image OCR endpoint", instance)
		}
	}

	dir, restore := setupProviderTestDir(t, "lingee_ocr.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Lingee-OCR")
	if provider == nil {
		t.Fatal("Lingee-OCR provider not found")
	}
	if _, ok := provider.ModelDriver.(*LingeeOCRModel); !ok {
		t.Fatalf("ModelDriver = %T, want *LingeeOCRModel", provider.ModelDriver)
	}
	if provider.URLSuffix.OCR != "parse/sync" || provider.URLHint == "" {
		t.Fatalf("unexpected catalog config: suffix=%q hint=%q", provider.URLSuffix.OCR, provider.URLHint)
	}
	if len(provider.URL) != 0 {
		t.Fatalf("self-hosted Lingee-OCR must not define a cloud URL: %v", provider.URL)
	}
	models, err := provider.ModelDriver.ListModels(t.Context(), nil)
	if err != nil || len(models) != 1 || models[0].Name != "Lingee-OCR" {
		t.Fatalf("ListModels = %+v, err=%v", models, err)
	}
}

func TestLingeeOCRImageParsesUpstreamContract(t *testing.T) {
	withSSRFBypass(t)
	image := paddleOCRProbePNG()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/parse/sync" {
			t.Errorf("request = %s %s, want POST /v1/parse/sync", r.Method, r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			t.Errorf("Content-Type = %q, want multipart/form-data", r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected Authorization header")
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		defer file.Close()
		content, _ := io.ReadAll(file)
		if header.Filename != "document.png" || string(content) != string(image) {
			t.Errorf("file = %q with %d bytes, want document.png with %d bytes", header.Filename, len(content), len(image))
		}
		if key := r.FormValue("api_key"); key != "dummy" {
			t.Errorf("api_key = %q, want dummy default", key)
		}
		if formats := r.FormValue("output_formats"); formats != "markdown" {
			t.Errorf("output_formats = %q, want markdown", formats)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lingeeSuccessResponse("# Invoice\n\nbody"))
	}))
	t.Cleanup(server.Close)

	driver := NewLingeeOCRModel(map[string]string{"default": server.URL + "/v1"}, URLSuffix{OCR: "parse/sync"})
	model := "Lingee-OCR"
	result, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if result == nil || result.Text == nil || *result.Text != "# Invoice\n\nbody" || len(result.Pages) != 0 {
		t.Fatalf("unexpected image result: %+v", result)
	}
}

func TestLingeeOCRRequiresHTTPSForConfiguredKey(t *testing.T) {
	withSSRFBypass(t)
	image := paddleOCRProbePNG()
	model := "Lingee-OCR"
	key := "lingee-secret"

	t.Run("configured key over HTTP sends nothing", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = io.WriteString(w, lingeeSuccessResponse("should not be reached"))
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		config := &APIConfig{ApiKey: &key}
		if _, err := driver.OCRFile(t.Context(), &model, image, nil, config, nil, nil); err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Fatalf("OCRFile error = %v, want HTTPS requirement", err)
		}
		if err := driver.VerifyOCRConnection(t.Context(), config); err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Fatalf("VerifyOCRConnection error = %v, want HTTPS requirement", err)
		}
		if hits.Load() != 0 {
			t.Fatalf("rejected HTTP requests reached server: %d", hits.Load())
		}
	})

	t.Run("keyless HTTP remains available", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.FormValue("api_key"); got != "dummy" {
				t.Errorf("api_key = %q, want dummy placeholder", got)
			}
			_, _ = io.WriteString(w, lingeeSuccessResponse("keyless"))
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		for _, configured := range []string{"", "   ", "dummy", " dummy "} {
			config := &APIConfig{ApiKey: &configured}
			if _, err := driver.OCRFile(t.Context(), &model, image, nil, config, nil, nil); err != nil {
				t.Fatalf("keyless APIKey %q over HTTP: %v", configured, err)
			}
		}
		if _, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil); err != nil {
			t.Fatalf("keyless HTTP: %v", err)
		}
	})

	t.Run("configured key over HTTPS is accepted", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.FormValue("api_key"); got != key {
				t.Errorf("api_key = %q, want configured key", got)
			}
			_, _ = io.WriteString(w, lingeeSuccessResponse("secure"))
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		driver.baseModel.httpClient.Transport = server.Client().Transport
		result, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{ApiKey: &key}, nil, nil)
		if err != nil || result == nil || result.Text == nil || *result.Text != "secure" {
			t.Fatalf("HTTPS with key: result=%+v err=%v", result, err)
		}
	})
}

func TestLingeeOCRErrorCodeClassification(t *testing.T) {
	withSSRFBypass(t)
	image := paddleOCRProbePNG()
	model := "Lingee-OCR"
	for _, tc := range []struct {
		name     string
		code     int
		rejected bool
	}{
		{name: "invalid parameter rejection", code: 1133, rejected: true},
		{name: "document parse failure remains retryable", code: 1137, rejected: false},
		{name: "rate limit remains retryable", code: 1101, rejected: false},
		{name: "concurrency limit remains retryable", code: 1124, rejected: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprintf(w, `{"code":%d,"message":"fixture failure","data":null}`, tc.code)
			}))
			defer server.Close()
			driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
			_, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("code %d", tc.code)) {
				t.Fatalf("error = %v, want code %d", err, tc.code)
			}
			var inputErr *localInputError
			if got := errors.As(err, &inputErr); got != tc.rejected {
				t.Fatalf("localInputError = %v, want %v", got, tc.rejected)
			}
			if got := IsRequestRejected(err); got != tc.rejected {
				t.Fatalf("IsRequestRejected = %v, want %v", got, tc.rejected)
			}
		})
	}
}

func TestLingeeOCRErrors(t *testing.T) {
	withSSRFBypass(t)
	image := paddleOCRProbePNG()
	model := "Lingee-OCR"

	t.Run("business error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"code":1137,"message":"Unable to decode document into valid page images.","data":null}`)
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		_, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "1137") || !strings.Contains(err.Error(), "Unable to decode") {
			t.Fatalf("error = %v, want business error details", err)
		}
	})

	t.Run("HTTP error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "server failed", http.StatusInternalServerError)
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		_, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil)
		var status *APIStatusError
		if !errors.As(err, &status) || status.Status != http.StatusInternalServerError {
			t.Fatalf("error = %v, want APIStatusError 500", err)
		}
	})

	t.Run("missing markdown", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"code":0,"data":{"task_id":"t","result":{"outputs":{}}}}`)
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		if _, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil); err == nil || !strings.Contains(err.Error(), "no markdown") {
			t.Fatalf("error = %v, want missing markdown error", err)
		}
	})

	t.Run("missing endpoint sends nothing", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(nil, URLSuffix{OCR: "parse/sync"})
		if _, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, nil, nil); err == nil {
			t.Fatal("missing endpoint error = nil")
		}
		if hits.Load() != 0 {
			t.Fatal("missing endpoint sent a request")
		}
	})

	t.Run("empty content is a local input error", func(t *testing.T) {
		driver := NewLingeeOCRModel(map[string]string{"default": "http://127.0.0.1:1"}, URLSuffix{OCR: "parse/sync"})
		_, err := driver.OCRFile(t.Context(), &model, nil, nil, &APIConfig{}, nil, nil)
		var inputErr *localInputError
		if !errors.As(err, &inputErr) || !IsRequestRejected(err) {
			t.Fatalf("error = %v, want localInputError", err)
		}
	})

	t.Run("timeout and cancellation", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}))
		defer server.Close()
		driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
		if _, err := driver.OCRFile(t.Context(), &model, image, nil, &APIConfig{}, &OCRConfig{Timeout: time.Nanosecond}, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout error = %v, want deadline exceeded", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := driver.OCRFile(ctx, &model, image, nil, &APIConfig{}, nil, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel error = %v, want canceled", err)
		}
	})
}

func TestLingeeOCRVerifyConnection(t *testing.T) {
	withSSRFBypass(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/parse/sync" || r.FormValue("api_key") != "dummy" || r.FormValue("output_formats") != "markdown" {
			t.Errorf("unexpected verification request: path=%q key=%q formats=%q", r.URL.Path, r.FormValue("api_key"), r.FormValue("output_formats"))
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("probe file missing: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		defer file.Close()
		if _, err := io.ReadAll(file); err != nil {
			t.Errorf("read probe: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lingeeSuccessResponse(""))
	}))
	t.Cleanup(server.Close)

	driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
	if err := driver.VerifyOCRConnection(t.Context(), &APIConfig{}); err != nil {
		t.Fatalf("VerifyOCRConnection: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"code":1137,"message":"failed","data":null}`)
	}))
	defer failing.Close()
	failDriver := NewLingeeOCRModel(map[string]string{"default": failing.URL}, URLSuffix{OCR: "parse/sync"})
	if err := failDriver.VerifyOCRConnection(t.Context(), &APIConfig{}); err == nil {
		t.Fatal("VerifyOCRConnection accepted a failed parse")
	}
}

func TestLingeeOCRDoesNotForwardRedirect(t *testing.T) {
	withSSRFBypass(t)
	var decoyHits atomic.Int32
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoyHits.Add(1)
		_, _ = io.WriteString(w, lingeeSuccessResponse("leaked"))
	}))
	defer decoy.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, decoy.URL+"/v1/parse/sync", http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	driver := NewLingeeOCRModel(map[string]string{"default": server.URL}, URLSuffix{OCR: "parse/sync"})
	model := "Lingee-OCR"
	_, err := driver.OCRFile(t.Context(), &model, paddleOCRProbePNG(), nil, &APIConfig{}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "refused redirect") {
		t.Fatalf("error = %v, want refused redirect", err)
	}
	if decoyHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests", decoyHits.Load())
	}
}
