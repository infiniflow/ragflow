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
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type teleOCRRecordedRequest struct {
	method   string
	path     string
	auth     string
	model    string
	prompt   string
	imageURL string
}

func encodeTeleOCRTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, image.White.C)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func writeTeleORChatResponse(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	quoted, _ := json.Marshal(content)
	_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`, quoted)
}

func teleOCRFactoryDriver(t *testing.T, baseURL string) ModelDriver {
	t.Helper()
	driver, err := NewModelFactory().CreateModelDriver("TeleOCR", map[string]string{"default": baseURL}, URLSuffix{
		Chat:   "chat/completions",
		Models: "models",
	})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	return driver
}

// The shipped TeleOCR config must resolve to the TeleOCR driver, which runs
// the layout pass and then recognizes each located region with its own prompt.
func TestTeleOCRProviderDrivesLayoutAndContentPipeline(t *testing.T) {
	var mu sync.Mutex
	var requests []teleOCRRecordedRequest
	var layoutOutput string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record := teleOCRRecordedRequest{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization")}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			mu.Lock()
			requests = append(requests, record)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"StarDoc-AI/TeleOCR","object":"model"}]}`))
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					ImageURL struct {
						URL string `json:"url"`
					} `json:"image_url"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		record.model = body.Model
		for _, message := range body.Messages {
			for _, part := range message.Content {
				switch part.Type {
				case "text":
					record.prompt = part.Text
				case "image_url":
					record.imageURL = part.ImageURL.URL
				}
			}
		}
		mu.Lock()
		requests = append(requests, record)
		mu.Unlock()
		if !strings.HasPrefix(record.imageURL, "data:image/png;base64,") {
			t.Errorf("image_url=%q, want PNG data URL", record.imageURL)
		}
		switch {
		case strings.Contains(record.prompt, "Analyze the image layout"):
			layoutOutput = "<box:100 80 900 180><label:title><up>\n" +
				"<box:100 200 900 400><label:table><up>\n" +
				"<box:600 450 900 700><label:image><up>\n" +
				"<box:100 750 900 800><label:equation><up>"
			writeTeleORChatResponse(w, layoutOutput)
		case strings.Contains(record.prompt, "table in OTSL format"):
			writeTeleORChatResponse(w, "<fcel>Item<fcel>Value<nl><fcel>A<fcel>42<nl>")
		case strings.Contains(record.prompt, "LaTeX format"):
			writeTeleORChatResponse(w, `x^2 + y^2 = z^2`)
		default:
			writeTeleORChatResponse(w, "Document title")
		}
	}))
	defer server.Close()

	driver := teleOCRFactoryDriver(t, server.URL+"/v1")
	if got := driver.Name(); got != "teleocr" {
		t.Fatalf("driver.Name() = %q, want teleocr", got)
	}
	if got := driver.NewInstance(map[string]string{"default": "http://other/v1"}).Name(); got != "teleocr" {
		t.Fatalf("NewInstance().Name() = %q, want teleocr", got)
	}

	modelName, apiKey := "StarDoc-AI/TeleOCR", "test-key"
	response, err := driver.OCRFile(t.Context(), &modelName, encodeTeleOCRTestPNG(t, 1000, 1000), nil,
		&APIConfig{ApiKey: &apiKey}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if response.Text == nil || !strings.Contains(*response.Text, "# Document title") ||
		!strings.Contains(*response.Text, "<table>") || !strings.Contains(*response.Text, "x^2 + y^2 = z^2") {
		t.Fatalf("text=%v", response.Text)
	}
	if len(response.Pages) != 1 {
		t.Fatalf("pages=%+v", response.Pages)
	}
	page := response.Pages[0]
	if page.Width != 1000 || page.Height != 1000 {
		t.Fatalf("page size=%vx%v", page.Width, page.Height)
	}
	if len(page.Blocks) != 4 {
		t.Fatalf("blocks=%+v", page.Blocks)
	}
	wantLabels := []string{"doc_title", "table", "image", "equation"}
	for i, want := range wantLabels {
		if page.Blocks[i].Label != want {
			t.Fatalf("block %d label=%q, want %q", i, page.Blocks[i].Label, want)
		}
	}
	if page.Blocks[0].Text != "# Document title" {
		t.Fatalf("title block=%+v", page.Blocks[0])
	}
	wantTitleBox := []float64{100, 80, 900, 180}
	for i := range wantTitleBox {
		if page.Blocks[0].BBox[i] != wantTitleBox[i] {
			t.Fatalf("title bbox=%v, want %v", page.Blocks[0].BBox, wantTitleBox)
		}
	}
	if got := page.Blocks[1].Text; got != "<table><tr><td>Item</td><td>Value</td></tr><tr><td>A</td><td>42</td></tr></table>" {
		t.Fatalf("table text=%q", got)
	}
	if page.Blocks[2].Text != "" || len(page.Blocks[2].BBox) != 4 {
		t.Fatalf("image block=%+v", page.Blocks[2])
	}
	if !strings.Contains(page.Blocks[3].Text, "$$\n") || !strings.Contains(page.Blocks[3].Text, "x^2 + y^2 = z^2") {
		t.Fatalf("equation block=%+v", page.Blocks[3])
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 4 {
		t.Fatalf("requests=%d, want layout plus 3 extracted blocks: %+v", len(requests), requests)
	}
	for _, request := range requests {
		if request.auth != "Bearer test-key" {
			t.Fatalf("Authorization=%q", request.auth)
		}
		if request.model != modelName {
			t.Fatalf("model=%q, want %q", request.model, modelName)
		}
	}
}

func TestTeleOCRVerificationListsOCRModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"StarDoc-AI/TeleOCR","object":"model"}]}`))
	}))
	defer server.Close()

	driver := teleOCRFactoryDriver(t, server.URL+"/v1")
	if driver.Name() != "teleocr" {
		t.Fatalf("driver.Name() = %q, want teleocr", driver.Name())
	}
	models, err := driver.ListModels(t.Context(), &APIConfig{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].Name != "StarDoc-AI/TeleOCR" || len(models[0].ModelTypes) != 1 || models[0].ModelTypes[0] != "ocr" {
		t.Fatalf("models=%+v", models)
	}
}

func TestTeleOCRTableConversionSpans(t *testing.T) {
	for _, tc := range []struct {
		name string
		otsl string
		want []string
	}{
		{
			name: "colspan",
			otsl: "<fcel>Merged<lcel><nl>",
			want: []string{`<td colspan="2">Merged</td>`},
		},
		{
			name: "rowspan",
			otsl: "<fcel>A<fcel>B<nl><ucel><fcel>D<nl>",
			want: []string{`<td rowspan="2">A</td>`, `<td>B</td>`, `<td>D</td>`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Content []struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"messages"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				prompt := ""
				for _, message := range body.Messages {
					for _, part := range message.Content {
						if part.Type == "text" {
							prompt = part.Text
						}
					}
				}
				switch {
				case strings.Contains(prompt, "Analyze the image layout"):
					writeTeleORChatResponse(w, "<box:100 100 900 900><label:table><up>")
				case strings.Contains(prompt, "table in OTSL format"):
					writeTeleORChatResponse(w, tc.otsl)
				default:
					writeTeleORChatResponse(w, "")
				}
			}))
			defer server.Close()

			driver := teleOCRFactoryDriver(t, server.URL+"/v1")
			if driver.Name() != "teleocr" {
				t.Fatalf("driver.Name() = %q, want teleocr", driver.Name())
			}
			modelName := "StarDoc-AI/TeleOCR"
			response, err := driver.OCRFile(t.Context(), &modelName, encodeTeleOCRTestPNG(t, 200, 200), nil, &APIConfig{}, nil, nil)
			if err != nil {
				t.Fatalf("OCRFile: %v", err)
			}
			got := response.Pages[0].Blocks[0].Text
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Fatalf("table=%q, want %q", got, want)
				}
			}
		})
	}
}

func TestTeleOCRRejectsIncompleteResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"partial"},"finish_reason":"length"}]}`))
	}))
	defer server.Close()

	driver := teleOCRFactoryDriver(t, server.URL+"/v1")
	if driver.Name() != "teleocr" {
		t.Fatalf("driver.Name() = %q, want teleocr", driver.Name())
	}
	modelName := "StarDoc-AI/TeleOCR"
	_, err := driver.OCRFile(t.Context(), &modelName, encodeTeleOCRTestPNG(t, 64, 64), nil, &APIConfig{}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "incomplete response") {
		t.Fatalf("err=%v, want incomplete response error", err)
	}
}
