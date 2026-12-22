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
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sangforOCRTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 250, G: 250, B: 250, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	return buf.Bytes()
}

// The shipped catalog must expose Sangfor-OCR as an OCR provider whose driver
// also resolves its image-OCR endpoint. On the unfixed tree the provider is
// absent, so model provider settings cannot offer or select it.
func TestSangforOCRProviderConfig(t *testing.T) {
	previous := GetProviderManager()
	t.Cleanup(func() { setProviderManager(previous) })

	if err := InitProviderManager(providerConfDir(t)); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Sangfor-OCR")
	if provider == nil {
		t.Fatal("Sangfor-OCR provider not found")
	}
	if provider.ModelDriver == nil || provider.ModelDriver.Name() != "sangfor-ocr" {
		t.Fatalf("Sangfor-OCR ModelDriver=%v, want driver name sangfor-ocr", provider.ModelDriver)
	}
	if len(provider.Models) != 1 || provider.Models[0].Name != "Sangfor-OCR" || !provider.Models[0].ModelTypeMap["ocr"] {
		t.Fatalf("Sangfor-OCR models=%+v, want Sangfor-OCR declared as ocr", provider.Models)
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" {
		t.Fatalf("Sangfor-OCR URLSuffix=%+v, want chat/models suffixes", provider.URLSuffix)
	}
	resolver, ok := provider.ModelDriver.(ImageOCREndpointResolver)
	if !ok {
		t.Fatalf("Sangfor-OCR driver %T does not implement ImageOCREndpointResolver", provider.ModelDriver)
	}

	withSSRFBypass(t)
	pngData := sangforOCRTestPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("%s %s, want POST /v1/chat/completions", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization=%q, want Bearer test-key", got)
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if body.Model != "Sangfor-OCR" {
			t.Errorf("model=%q, want Sangfor-OCR", body.Model)
		}
		var imageURL, prompt string
		for _, message := range body.Messages {
			if len(message.Content) == 0 || message.Content[0] != '[' {
				continue
			}
			var contentParts []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Image struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if err := json.Unmarshal(message.Content, &contentParts); err != nil {
				t.Errorf("decode message content: %v", err)
				continue
			}
			for _, content := range contentParts {
				switch content.Type {
				case "image_url":
					imageURL = content.Image.URL
				case "text":
					prompt = content.Text
				}
			}
		}
		if !strings.Contains(imageURL, "data:image/png;base64,") {
			t.Errorf("image_url=%q, want a PNG data URL", imageURL)
		}
		if strings.HasPrefix(imageURL, "data:image/png;base64,") {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(imageURL, "data:image/png;base64,"))
			if err != nil || !bytes.Equal(raw, pngData) {
				t.Errorf("uploaded image bytes did not round-trip: err=%v", err)
			}
		}
		if prompt != "\nText Recognition:" {
			t.Errorf("prompt=%q, want Sangfor-OCR's recognition prompt", prompt)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"# Parsed\n\nMass is \\(mc^2\\).\n\n<fcel>A<fcel>B<nl><|im_end|>"}}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`))
	}))
	defer server.Close()

	apiKey := "test-key"
	baseURL := server.URL + "/v1"
	endpoint, err := resolver.ResolveImageOCREndpoint(&APIConfig{ApiKey: &apiKey, BaseURL: &baseURL})
	if err != nil || endpoint != baseURL {
		t.Fatalf("ResolveImageOCREndpoint: endpoint=%q err=%v, want %q", endpoint, err, baseURL)
	}
	driver := provider.ModelDriver.NewInstance(map[string]string{"default": baseURL})
	modelName := "Sangfor-OCR"
	response, err := driver.OCRFile(t.Context(), &modelName, pngData, nil, &APIConfig{ApiKey: &apiKey}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if response == nil || response.Text == nil {
		t.Fatalf("OCRFile response=%+v, want text", response)
	}
	text := *response.Text
	for _, want := range []string{"# Parsed", "$mc^2$", "<table><tr><td>A</td><td>B</td></tr></table>"} {
		if !strings.Contains(text, want) {
			t.Errorf("OCR text %q does not contain %q", text, want)
		}
		if strings.Contains(text, "<|im_end|>") {
			t.Errorf("OCR text %q still contains the model end token", text)
		}
	}

	model, err := GetProviderManager().GetModelByName("Sangfor-OCR", "Sangfor-OCR")
	if err != nil || model == nil {
		t.Fatalf("GetModelByName: model=%v err=%v", model, err)
	}
}

// A truncated page response must fail rather than return partial Markdown.
func TestSangforOCRRejectsIncompleteResponse(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`))
	}))
	defer server.Close()

	driver, err := NewModelFactory().CreateModelDriver("Sangfor-OCR", map[string]string{"default": server.URL + "/v1"}, URLSuffix{Chat: "chat/completions", Models: "models"})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if driver.Name() != "sangfor-ocr" {
		t.Fatalf("driver=%q, want sangfor-ocr", driver.Name())
	}
	modelName := "Sangfor-OCR"
	apiKey := "test-key"
	if _, err := driver.OCRFile(t.Context(), &modelName, sangforOCRTestPNG(t), nil, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("OCRFile error=%v, want incomplete response error", err)
	}
}
