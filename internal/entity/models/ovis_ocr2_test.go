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
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
)

func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOvisOCR2FactoryAndEndpoint(t *testing.T) {
	suffix := URLSuffix{Chat: "chat/completions", Models: "models"}
	driver, err := NewModelFactory().CreateModelDriver("OvisOCR2", map[string]string{"default": "http://example.invalid/v1"}, suffix)
	if err != nil {
		t.Fatalf("CreateModelDriver(OvisOCR2): %v", err)
	}
	if driver.Name() != "ovisocr2" {
		t.Fatalf("Name() = %q, want ovisocr2", driver.Name())
	}
	inst := driver.NewInstance(map[string]string{"default": "http://other.invalid/v1"})
	if inst.Name() != "ovisocr2" {
		t.Fatalf("NewInstance Name() = %q, want ovisocr2", inst.Name())
	}
	resolver, ok := inst.(ImageOCREndpointResolver)
	if !ok {
		t.Fatalf("OvisOCR2 driver must implement ImageOCREndpointResolver")
	}
	custom := "http://ocr.local:8000/v1"
	got, err := resolver.ResolveImageOCREndpoint(&APIConfig{BaseURL: &custom})
	if err != nil || got != custom {
		t.Fatalf("ResolveImageOCREndpoint = (%q, %v), want (%q, nil)", got, err, custom)
	}
}

func TestOvisOCR2ListModelsAndConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q, want /v1/models", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"object":"list","data":[{"id":"ATH-MaaS/OvisOCR2","object":"model"}]}`)
	}))
	defer srv.Close()

	baseURL := srv.URL + "/v1"
	driver := &ovisOCR2Model{NewVllmModel(nil, URLSuffix{Chat: "chat/completions", Models: "models"})}
	driver.baseModel.httpClient = srv.Client()

	models, err := driver.ListModels(t.Context(), &APIConfig{BaseURL: &baseURL})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].Name != "ATH-MaaS/OvisOCR2" || len(models[0].ModelTypes) != 1 || models[0].ModelTypes[0] != "ocr" {
		t.Fatalf("ListModels = %+v, want single ocr model ATH-MaaS/OvisOCR2", models)
	}
	if err := driver.VerifyOCRConnection(t.Context(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("VerifyOCRConnection: %v", err)
	}
}

func TestOvisOCR2OCRFileImage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q, want /v1/chat/completions", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-key" {
			t.Errorf("Authorization = %q, want Bearer secret-key", got)
		}
		var req struct {
			Model       string  `json:"model"`
			Temperature float64 `json:"temperature"`
			MaxTokens   int     `json:"max_tokens"`
			Messages    []struct {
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Model != "ATH-MaaS/OvisOCR2" || req.Temperature != 0 || req.MaxTokens != 4096 {
			t.Errorf("unexpected request params: model=%q temp=%v max_tokens=%d", req.Model, req.Temperature, req.MaxTokens)
		}
		if len(req.Messages) != 1 || req.Messages[0].Role != "user" || len(req.Messages[0].Content) != 2 {
			t.Errorf("unexpected messages: %+v", req.Messages)
			return
		}
		imgPart := req.Messages[0].Content[0]
		textPart := req.Messages[0].Content[1]
		b64, ok := strings.CutPrefix(imgPart.Image.URL, "data:image/png;base64,")
		if !ok || imgPart.Type != "image_url" {
			t.Errorf("unexpected image part: %+v", imgPart)
			return
		}
		cfg, err := png.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)))
		if err != nil || cfg.Width > ovisOCR2MaxEdge || cfg.Height > ovisOCR2MaxEdge {
			t.Errorf("unexpected encoded image: %+v, err=%v", cfg, err)
			return
		}
		if textPart.Type != "text" || textPart.Text != ovisOCR2PagePrompt {
			t.Errorf("unexpected prompt: %q", textPart.Text)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"# Heading\n\nEnergy \\(E=mc^2\\)\n\n<table><tr><td>A</td><td>B</td></tr></table>\n\n<img src=\"images/bbox_10_20_300_400.jpg\" />"}}],"usage":{"prompt_tokens":120,"completion_tokens":45,"total_tokens":165}}`)
	}))
	defer srv.Close()

	baseURL := srv.URL + "/v1"
	apiKey := "secret-key"
	modelName := "ATH-MaaS/OvisOCR2"
	driver := &ovisOCR2Model{NewVllmModel(nil, URLSuffix{Chat: "chat/completions", Models: "models"})}
	driver.baseModel.httpClient = srv.Client()

	var usage common.ModelUsage
	resp, err := driver.OCRFile(t.Context(), &modelName, encodeTestPNG(t, 2400, 1200), nil, &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey}, nil, &usage)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if resp == nil || resp.Text == nil {
		t.Fatalf("OCRFile returned nil text")
	}
	for _, want := range []string{"# Heading", "$E=mc^2$", "<table><tr><td>A</td><td>B</td></tr></table>", `<img src="images/bbox_10_20_300_400.jpg" />`} {
		if !strings.Contains(*resp.Text, want) {
			t.Errorf("expected %q in %q", want, *resp.Text)
		}
	}
	if usage.InputTokens != 120 || usage.OutputTokens != 45 || usage.TotalTokens != 165 {
		t.Errorf("usage = %+v, want 120/45/165", usage)
	}
}

func TestOvisOCR2OCRFileGuards(t *testing.T) {
	baseURL := "http://127.0.0.1:8000/v1"
	driver := &ovisOCR2Model{NewVllmModel(nil, URLSuffix{Chat: "chat/completions"})}

	t.Run("missing model name", func(t *testing.T) {
		empty := "   "
		if _, err := driver.OCRFile(t.Context(), &empty, []byte("x"), nil, &APIConfig{BaseURL: &baseURL}, nil, nil); err == nil {
			t.Fatal("expected error for blank model name")
		}
	})
	t.Run("empty content", func(t *testing.T) {
		model := "ATH-MaaS/OvisOCR2"
		if _, err := driver.OCRFile(t.Context(), &model, nil, nil, &APIConfig{BaseURL: &baseURL}, nil, nil); err == nil {
			t.Fatal("expected error for empty content")
		}
	})
	t.Run("invalid image", func(t *testing.T) {
		model := "ATH-MaaS/OvisOCR2"
		if _, err := driver.OCRFile(t.Context(), &model, []byte("not-an-image"), nil, &APIConfig{BaseURL: &baseURL}, nil, nil); err == nil {
			t.Fatal("expected error for invalid image bytes")
		}
	})
}

func TestOvisOCR2Markdown(t *testing.T) {
	codeBackticks := "```tex\n\\(literal\\) and \\[block\\]\n```"
	codeTildes := "~~~text\n\\(still literal\\)\n~~~"
	table := "<table><tr><td>\\(x+y\\)</td><td>42</td></tr></table>"
	img := `<img src="images/bbox_100_200_500_600.jpg" />`
	input := "Inline \\(a+b\\)\n\n\\[c=d\\]\n\n" + table + "\n\n" + img + "\n\n" + codeBackticks + "\n\n" + codeTildes
	got := ovisOCR2Markdown(input)
	for _, want := range []string{"$a+b$", "$$c=d$$", "<table><tr><td>$x+y$</td><td>42</td></tr></table>", img, codeBackticks, codeTildes} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
}

func TestOvisOCR2RejectsIncompletePage(t *testing.T) {
	for _, body := range []string{
		`{"choices":[]}`,
		`{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`,
		`{"choices":[{"message":{}}]}`,
	} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if key := r.Header.Get("Authorization"); key != "" {
					t.Errorf("unexpected credentials: %q", key)
				}
				_, _ = fmt.Fprint(w, body)
			}))
			defer srv.Close()
			config := &APIConfig{BaseURL: &srv.URL}
			driver := &ovisOCR2Model{NewVllmModel(nil, URLSuffix{})}
			driver.baseModel.httpClient = srv.Client()
			if text, err := driver.recognizePage(t.Context(), srv.URL, "ATH-MaaS/OvisOCR2", "data:image/png;base64,test", config, &TokenUsage{}); err == nil || text != "" {
				t.Fatalf("text=%q, err=%v", text, err)
			}
		})
	}
}
