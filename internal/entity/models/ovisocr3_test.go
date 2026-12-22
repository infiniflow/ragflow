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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newOvisOCR3DriverForTest(t *testing.T, baseURL string) ModelDriver {
	t.Helper()
	withSSRFBypass(t)
	driver, err := NewModelFactory().CreateModelDriver("OvisOCR3", map[string]string{"default": baseURL}, URLSuffix{Chat: "chat/completions", Models: "models"})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if driver.Name() != "ovisocr3" {
		t.Fatalf("driver Name()=%q, want ovisocr3", driver.Name())
	}
	return driver
}

func ovisOCR3TestImage(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func ovisOCR3CallForTest(t *testing.T, driver ModelDriver, content []byte, url *string) (*OCRFileResponse, error) {
	t.Helper()
	model, key := "ATH-MaaS/OvisOCR3", "test-key"
	return driver.OCRFile(t.Context(), &model, content, url, &APIConfig{ApiKey: &key}, nil, nil)
}

func TestOvisOCR3ProviderConfig(t *testing.T) {
	if err := InitProviderManager(providerConfDir(t)); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("OvisOCR3")
	if provider == nil {
		t.Fatal("OvisOCR3 provider not found")
	}
	if provider.ModelDriver.Name() != "ovisocr3" {
		t.Fatalf("ModelDriver.Name()=%q, want ovisocr3", provider.ModelDriver.Name())
	}
	if _, ok := provider.ModelDriver.(ImageOCREndpointResolver); !ok {
		t.Fatal("OvisOCR3 driver does not implement ImageOCREndpointResolver")
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" {
		t.Fatalf("URLSuffix=%+v", provider.URLSuffix)
	}
	if provider.ModelDriver.NewInstance(map[string]string{"default": "http://other"}).Name() != "ovisocr3" {
		t.Fatal("NewInstance did not keep the OvisOCR3 driver")
	}
	if len(provider.Models) != 1 || provider.Models[0].Name != "ATH-MaaS/OvisOCR3" || !provider.Models[0].ModelTypeMap["ocr"] {
		t.Fatalf("models=%+v", provider.Models)
	}
}

func TestOvisOCR3FileParsesPage(t *testing.T) {
	withSSRFBypass(t)
	var request struct {
		Model       string  `json:"model"`
		Temperature float64 `json:"temperature"`
		MaxTokens   int     `json:"max_tokens"`
		Template    struct {
			EnableThinking bool `json:"enable_thinking"`
		} `json:"chat_template_kwargs"`
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Image struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"content"`
		} `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization=%q", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"\n<img src=\"images/bbox_0_0_100_100.jpg\" />\n\n# Title\n\n<table><tr><td>Cell</td></tr></table>\n\nFormula $x^2$ "}}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`)
	}))
	defer server.Close()

	driver := newOvisOCR3DriverForTest(t, server.URL+"/v1")
	response, err := ovisOCR3CallForTest(t, driver, ovisOCR3TestImage(t), nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	want := "# Title\n\n<table><tr><td>Cell</td></tr></table>\n\nFormula $x^2$"
	if response.Text == nil || *response.Text != want {
		t.Fatalf("text=%v, want %q", response.Text, want)
	}
	if request.Model != "ATH-MaaS/OvisOCR3" || request.Temperature != 0 || request.MaxTokens != 16384 || request.Template.EnableThinking {
		t.Fatalf("request options=%+v", request)
	}
	if len(request.Messages) != 1 || request.Messages[0].Role != "user" || len(request.Messages[0].Content) != 2 {
		t.Fatalf("messages=%+v", request.Messages)
	}
	content := request.Messages[0].Content
	if content[0].Type != "image_url" || content[1].Type != "text" || !strings.Contains(content[1].Text, "natural human reading order") || !strings.Contains(content[1].Text, "<table>...</table>") {
		t.Fatalf("content=%+v", content)
	}
	b64, ok := strings.CutPrefix(content[0].Image.URL, "data:image/png;base64,")
	if !ok {
		t.Fatalf("image url=%q", content[0].Image.URL)
	}
	img, err := png.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)))
	if err != nil || img.Width < 1 || img.Height < 1 {
		t.Fatalf("image=%+v err=%v", img, err)
	}
}

func TestOvisOCR3CleansRepeatedTail(t *testing.T) {
	withSSRFBypass(t)
	prefix := strings.Repeat("Document text. ", 600)
	repeated := strings.Repeat("repeat tail. ", 10)
	content := prefix + repeated
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"finish_reason": "stop", "message": map[string]string{"content": content}}},
		})
		_, _ = w.Write(body)
	}))
	defer server.Close()

	driver := newOvisOCR3DriverForTest(t, server.URL+"/v1")
	response, err := ovisOCR3CallForTest(t, driver, ovisOCR3TestImage(t), nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if got, want := *response.Text, prefix+"repeat tail."; got != want {
		t.Fatalf("repeated tail was not cleaned: got %d chars, want %d", len(got), len(want))
	}
}

func TestOvisOCR3RejectsIncompletePage(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"no choices", `{"choices":[]}`},
		{"length finish", `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`},
		{"missing content", `{"choices":[{"message":{}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			driver := newOvisOCR3DriverForTest(t, server.URL+"/v1")
			response, err := ovisOCR3CallForTest(t, driver, ovisOCR3TestImage(t), nil)
			if err == nil {
				t.Fatalf("OCRFile succeeded with %+v", response)
			}
		})
	}
}
