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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func xinferenceOCRPNG(t *testing.T) []byte {
	t.Helper()
	var src bytes.Buffer
	if err := png.Encode(&src, image.NewGray(image.Rect(0, 0, 16, 32))); err != nil {
		t.Fatal(err)
	}
	return src.Bytes()
}

func TestXinferenceTeleOCR(t *testing.T) {
	withSSRFBypass(t)
	src := xinferenceOCRPNG(t)
	const text = "Section 1\n检查结果"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/images/ocr" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("unexpected Authorization %q", got)
		}
		if got := r.FormValue("model"); got != "local-docs" {
			t.Errorf("model=%q", got)
		}
		f, _, err := r.FormFile("image")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil || !bytes.Equal(data, src) {
			t.Errorf("image differs from input, err=%v", err)
		}
		_ = json.NewEncoder(w).Encode(text)
	}))
	defer srv.Close()
	model := "local-docs"
	x := newXinferenceForTest(srv.URL + "/v1/")
	got, err := x.OCRFile(t.Context(), &model, src, nil, &APIConfig{}, nil, nil)
	if err != nil || got == nil || got.Text == nil || *got.Text != text {
		t.Fatalf("OCRFile=%+v, err=%v", got, err)
	}
}

func TestXinferenceOCRResponseErrors(t *testing.T) {
	withSSRFBypass(t)
	src := xinferenceOCRPNG(t)
	model := "TeleOCR"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer key" {
			t.Errorf("Authorization=%q", got)
		}
		switch r.URL.Path {
		case "/busy/v1/images/ocr":
			w.Header().Set("Retry-After", "3")
			http.Error(w, "private OCR input", http.StatusTooManyRequests)
		case "/wrong/v1/images/ocr":
			_, _ = io.WriteString(w, `{"text":"not a JSON string"}`)
		case "/empty/v1/images/ocr":
			_, _ = io.WriteString(w, "null")
		default:
			t.Errorf("unexpected call to %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	key := "key"
	x := newXinferenceForTest(srv.URL)
	for _, path := range []string{"busy", "wrong", "empty"} {
		baseURL := srv.URL + "/" + path
		_, err := x.OCRFile(t.Context(), &model, src, nil, &APIConfig{BaseURL: &baseURL, ApiKey: &key}, nil, nil)
		if err == nil {
			t.Fatalf("%s: expected error", path)
		}
		if path == "busy" {
			var status *APIStatusError
			if !errors.As(err, &status) || status.Status != 429 || status.RetryAfter != 3*time.Second || strings.Contains(err.Error(), "private OCR input") {
				t.Fatalf("unexpected API error: %v", err)
			}
		}
	}
}

func TestXinferenceOCRValidation(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected OCR request to %s", r.URL.Path)
	}))
	defer srv.Close()
	x := newXinferenceForTest(srv.URL)
	model := "TeleOCR"
	src := xinferenceOCRPNG(t)
	if _, err := x.OCRFile(t.Context(), &model, src, nil, nil, &OCRConfig{Timeout: time.Nanosecond}, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected OCR deadline, got %v", err)
	}
	if _, err := x.OCRFile(t.Context(), &model, []byte("unsupported"), nil, nil, nil, nil); err == nil {
		t.Error("accepted non-image input")
	}
	if _, err := x.OCRFile(t.Context(), nil, src, nil, nil, nil, nil); err == nil {
		t.Error("accepted missing model")
	}
	x.baseModel.URLSuffix.OCR = ""
	if _, err := x.OCRFile(t.Context(), &model, src, nil, nil, nil, nil); err == nil {
		t.Error("accepted missing OCR endpoint")
	}
}
