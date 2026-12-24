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
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOvisOCR3Factory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("OvisOCR3", nil, URLSuffix{Chat: "chat/completions", Models: "models"})
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []ModelDriver{driver, driver.NewInstance(nil)} {
		if model.Name() != "ovisocr3" {
			t.Fatalf("OvisOCR3 resolved to %T (%q), want ovisocr3", model, model.Name())
		}
		if _, ok := model.(ImageOCREndpointResolver); !ok {
			t.Fatalf("%T cannot resolve a configured image OCR endpoint", model)
		}
	}
}

func TestOvisOCR3Markdown(t *testing.T) {
	const table = "<table><tr><td>某型号</td></tr></table>"
	const text = "# 订货单\n\n" + table + "\n\n$E=mc^2$"
	const region = `<img src="images/bbox_1_20_630_999.jpg" />`
	if got := ovisOCR3Markdown(text + "\n\n" + region); got != text {
		t.Fatalf("unexpected Markdown %q", got)
	}
	prefix := strings.Repeat("甲乙丙丁", 2000)
	if got := ovisOCR3Markdown(prefix + "\n" + strings.Repeat("数量", 52) + "数"); got != prefix+"\n数量数" {
		t.Error("repeated Unicode tail was not collapsed")
	}
	if got := ovisOCR3Markdown(strings.Repeat(table, 6)); got != strings.Repeat(table, 6) {
		t.Error("lost repeated rows on a short page")
	}
}

func TestOvisOCR3RequestErrors(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewGray(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	const truncated = `{"choices":[{"message":{"content":"partial"},"finish_reason":"length"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected authorization on a keyless instance")
		}
		_, _ = w.Write([]byte(truncated))
	}))
	defer server.Close()
	driver := newOvisOCR3Model(nil, URLSuffix{Chat: "chat/completions"})
	driver.baseModel.httpClient = server.Client()
	cfg := &APIConfig{BaseURL: &server.URL}
	model := "ATH-MaaS/OvisOCR3"
	recognize := func(ctx context.Context, opts *OCRConfig) error {
		result, err := driver.OCRFile(ctx, &model, imageData.Bytes(), nil, cfg, opts, nil)
		if result != nil {
			t.Errorf("unexpected partial result: %+v", result)
		}
		return err
	}
	if err := recognize(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "length") {
		t.Fatalf("truncated page: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := recognize(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := recognize(t.Context(), &OCRConfig{Timeout: time.Nanosecond}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}
