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
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// youtuParsingOmniProviderFile finds the provider config that exposes
// Youtu-Parsing-Omni as an OCR model. Scanning the catalog keeps the test
// focused on the observable provider entry instead of a hard-coded filename.
func youtuParsingOmniProviderFile(t *testing.T) string {
	t.Helper()
	dir := providerConfDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		var provider Provider
		if err := json.Unmarshal(raw, &provider); err != nil {
			continue
		}
		for _, model := range provider.Models {
			if model != nil && model.Name == "Youtu-Parsing-Omni" {
				return entry.Name()
			}
		}
	}
	t.Fatal("conf/models does not expose Youtu-Parsing-Omni as a model provider")
	return ""
}

func youtuParsingOmniTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	return buf.Bytes()
}

func TestYoutuParsingOmniProviderConfig(t *testing.T) {
	file := youtuParsingOmniProviderFile(t)
	dir, restore := setupProviderTestDir(t, file)
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Youtu-Parsing-Omni")
	if provider == nil {
		t.Fatal("Youtu-Parsing-Omni provider not found")
	}
	if provider.ModelDriver == nil || provider.ModelDriver.Name() != "youtu-parsing-omni" {
		t.Fatalf("ModelDriver=%T name=%v, want youtu-parsing-omni driver", provider.ModelDriver, provider.ModelDriver)
	}
	if _, ok := provider.ModelDriver.(ImageOCREndpointResolver); !ok {
		t.Fatalf("ModelDriver=%T does not resolve image OCR endpoints", provider.ModelDriver)
	}
	if len(provider.Models) != 1 || provider.Models[0].Name != "Youtu-Parsing-Omni" ||
		!provider.Models[0].ModelTypeMap["ocr"] {
		t.Fatalf("models=%+v, want one Youtu-Parsing-Omni ocr model", provider.Models)
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" {
		t.Fatalf("url_suffix=%+v", provider.URLSuffix)
	}
	if got := provider.ModelDriver.NewInstance(map[string]string{"default": "http://example.test/v1"}); got == nil || got.Name() != "youtu-parsing-omni" {
		t.Fatalf("NewInstance=%v", got)
	}
	baseURL := "http://example.test/v1"
	endpoint, err := provider.ModelDriver.(ImageOCREndpointResolver).ResolveImageOCREndpoint(&APIConfig{BaseURL: &baseURL})
	if err != nil || endpoint != baseURL {
		t.Fatalf("ResolveImageOCREndpoint=%q, %v; want %q", endpoint, err, baseURL)
	}
}

func TestYoutuParsingOmniOCRFileParsesDocument(t *testing.T) {
	file := youtuParsingOmniProviderFile(t)
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, file)
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Youtu-Parsing-Omni")
	if provider == nil {
		t.Fatal("Youtu-Parsing-Omni provider not found")
	}

	var chatCalls atomic.Int32
	answer := "```json\n" + `{
  "modality": "image",
  "subtype": "document",
  "elements": [
    {"id": "e5", "category": "text", "bbox": "<box><x_100><y_800><x_900><y_900></box>", "content": {"text": "Body paragraph."}},
    {"id": "e1", "category": "title", "bbox": "<box><x_100><y_50><x_800><y_120></box>", "content": {"text": "Quarterly Report"}},
    {"id": "e4", "category": "formula", "bbox": "<box><x_100><y_700><x_400><y_760></box>", "content": {"latex": "E=mc^2"}},
    {"id": "e2", "category": "table", "bbox": "<box><x_100><y_300><x_500><y_400></box>", "content": {"otsl": "<start>0<content>A<start>1<content>B\n<start>0<content>C<start>1<content>D"}},
    {"id": "e3", "category": "figure", "bbox": "<box><x_500><y_500><x_600><y_600></box>", "content": {"caption": "Diagram"}}
  ],
  "reading_order": ["e1", "e2", "e3", "e4", "e5"]
}` + "\n```<|image_pad|><|end_of_text|>"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[100,200]}`))
		case "/v1/chat/completions":
			chatCalls.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("method=%q", r.Method)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
				t.Errorf("Authorization=%q, want bearer token", got)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if body["model"] != "Youtu-Parsing-Omni" {
				t.Errorf("model=%v", body["model"])
			}
			if body["temperature"] != float64(0) || body["max_tokens"] != float64(32768) ||
				body["min_tokens"] != float64(16) || body["skip_special_tokens"] != false {
				t.Errorf("decoding parameters=%v", body)
			}
			template, _ := body["chat_template_kwargs"].(map[string]any)
			if template["enable_parsing"] != true || template["enable_thinking"] != false {
				t.Errorf("chat_template_kwargs=%v", body["chat_template_kwargs"])
			}
			messages, _ := body["messages"].([]any)
			if len(messages) != 1 {
				t.Errorf("messages=%v", body["messages"])
			} else {
				message, _ := messages[0].(map[string]any)
				content, _ := message["content"].([]any)
				if len(content) != 2 {
					t.Errorf("content=%v", message["content"])
				} else {
					imagePart, _ := content[0].(map[string]any)
					imageURL, _ := imagePart["image_url"].(map[string]any)
					url, _ := imageURL["url"].(string)
					if imagePart["type"] != "image_url" || !strings.HasPrefix(url, "data:image/png;base64,") {
						t.Errorf("image content=%v", content[0])
					} else if decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/png;base64,")); err != nil || len(decoded) == 0 {
						t.Errorf("image data not base64 PNG: %v", err)
					}
					textPart, _ := content[1].(map[string]any)
					prompt, _ := textPart["text"].(string)
					if textPart["type"] != "text" || !strings.Contains(strings.ToLower(prompt), "document parsing") {
						t.Errorf("text content=%v", content[1])
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"finish_reason": "stop",
					"message":       map[string]any{"content": answer},
				}},
				"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18},
			})
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	baseURL, key := server.URL+"/v1", "test-key"
	driver := provider.ModelDriver.NewInstance(map[string]string{"default": baseURL})
	modelName := "Youtu-Parsing-Omni"
	response, err := driver.OCRFile(t.Context(), &modelName, youtuParsingOmniTestPNG(t), nil,
		&APIConfig{ApiKey: &key, BaseURL: &baseURL}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if response == nil || response.Text == nil {
		t.Fatalf("response=%+v", response)
	}
	wantText := "Quarterly Report\n\n<table><tr><td>A</td><td>B</td></tr><tr><td>C</td><td>D</td></tr></table>\n\n$$E=mc^2$$\n\nBody paragraph."
	if *response.Text != wantText {
		t.Fatalf("text=%q\nwant  %q", *response.Text, wantText)
	}
	if len(response.Pages) != 1 || !response.Pages[0].Normalized {
		t.Fatalf("pages=%+v, want one normalized page", response.Pages)
	}
	page := response.Pages[0]
	if len(page.Blocks) != 5 {
		t.Fatalf("blocks=%+v, want 5 reading-order blocks", page.Blocks)
	}
	wantLabels := []string{"title", "table", "figure", "formula", "text"}
	wantBBoxes := [][]float64{
		{0.1, 0.05, 0.8, 0.12},
		{0.1, 0.3, 0.5, 0.4},
		{0.5, 0.5, 0.6, 0.6},
		{0.1, 0.7, 0.4, 0.76},
		{0.1, 0.8, 0.9, 0.9},
	}
	for i, block := range page.Blocks {
		if block.Label != wantLabels[i] {
			t.Errorf("block[%d].Label=%q, want %q", i, block.Label, wantLabels[i])
		}
		if len(block.BBox) != 4 {
			t.Errorf("block[%d].BBox=%v", i, block.BBox)
			continue
		}
		for j, want := range wantBBoxes[i] {
			if math.Abs(block.BBox[j]-want) > 1e-9 {
				t.Errorf("block[%d].BBox[%d]=%v, want %v", i, j, block.BBox[j], want)
			}
		}
	}
	if page.Blocks[2].Text != "" {
		t.Errorf("figure block text=%q, want media-only region", page.Blocks[2].Text)
	}
	if got := chatCalls.Load(); got != 1 {
		t.Fatalf("chat calls=%d, want 1", got)
	}
}

func TestYoutuParsingOmniOCRFileErrors(t *testing.T) {
	file := youtuParsingOmniProviderFile(t)
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, file)
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Youtu-Parsing-Omni")
	if provider == nil {
		t.Fatal("Youtu-Parsing-Omni provider not found")
	}

	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"http error":            {http.StatusUnauthorized, `{"error":{"message":"invalid api key"}}`},
		"no choices":            {http.StatusOK, `{"choices":[]}`},
		"invalid document json": {http.StatusOK, "{\"choices\":[{\"finish_reason\":\"stop\",\"message\":{\"content\":\"```json\\n{not json}\\n```\"}}]}"},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			baseURL, key := server.URL+"/v1", "test-key"
			driver := provider.ModelDriver.NewInstance(map[string]string{"default": baseURL})
			modelName := "Youtu-Parsing-Omni"
			if _, err := driver.OCRFile(context.Background(), &modelName, youtuParsingOmniTestPNG(t), nil,
				&APIConfig{ApiKey: &key, BaseURL: &baseURL}, nil, nil); err == nil {
				t.Fatalf("OCRFile succeeded for %s", name)
			}
		})
	}
}
