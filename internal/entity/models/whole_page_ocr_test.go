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

type wholePageTestDriver interface {
	ModelDriver
	OCRFile(ctx context.Context, model *string, content []byte, filename *string, config *APIConfig, options *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error)
	VerifyOCRConnection(ctx context.Context, config *APIConfig) error
	setTestHTTPClient(c *http.Client)
	recognizePageForTest(ctx context.Context, endpoint, model, imageURL string, config *APIConfig, total *TokenUsage) (string, error)
}

func (m *pageOCRModel) setTestHTTPClient(c *http.Client) {
	m.baseModel.httpClient = c
}

func (m *pageOCRModel) recognizePageForTest(ctx context.Context, endpoint, model, imageURL string, config *APIConfig, total *TokenUsage) (string, error) {
	return m.recognizePage(ctx, endpoint, model, imageURL, config, total)
}

type wholePageTestProvider struct {
	providerName  string
	driverName    string
	modelID       string
	wantPrompt    string
	wantMaxTokens int
	wantThinking  bool
	stripsBbox    bool
	newDriver     func(URLSuffix) wholePageTestDriver
	postProcess   func(string) string
}

var wholePageTestProviders = []wholePageTestProvider{
	{
		providerName:  "XiaomiOCR",
		driverName:    "xiaomiocr",
		modelID:       "SeerRay-Lab/Xiaomi-OCR-0",
		wantPrompt:    xiaomiPagePrompt,
		wantMaxTokens: 4096,
		wantThinking:  true,
		stripsBbox:    false,
		newDriver:     func(s URLSuffix) wholePageTestDriver { return newXiaomiOCRModel(nil, s) },
		postProcess:   xiaomiOCRMarkdown,
	},
	{
		providerName:  "OvisOCR2",
		driverName:    "ovisocr2",
		modelID:       "ATH-MaaS/OvisOCR2",
		wantPrompt:    ovisOCR2PagePrompt,
		wantMaxTokens: 16384,
		wantThinking:  true,
		stripsBbox:    true,
		newDriver:     func(s URLSuffix) wholePageTestDriver { return newOvisOCR2Model(nil, s) },
		postProcess:   ovisOCR2Markdown,
	},
}

type wholePageChatReq struct {
	Model       string          `json:"model"`
	Temperature float64         `json:"temperature"`
	MaxTokens   int             `json:"max_tokens"`
	Template    map[string]bool `json:"chat_template_kwargs"`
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

func encodeWholePageTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assertWholePageChatRequest(t *testing.T, r *http.Request, p wholePageTestProvider) {
	t.Helper()
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer secret-key" {
		t.Errorf("unexpected request path=%q auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		return
	}
	var req wholePageChatReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		return
	}
	if req.Model != p.modelID || req.Temperature != 0 || req.MaxTokens != p.wantMaxTokens {
		t.Errorf("unexpected params: model=%q temp=%v max_tokens=%d (want %d)", req.Model, req.Temperature, req.MaxTokens, p.wantMaxTokens)
	}
	if p.wantThinking {
		if thinking, ok := req.Template["enable_thinking"]; !ok || thinking {
			t.Errorf("expected enable_thinking=false, got %v", req.Template)
		}
	}
	assertWholePageChatMessage(t, req, p.wantPrompt)
}

func assertWholePageChatMessage(t *testing.T, req wholePageChatReq, wantPrompt string) {
	t.Helper()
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
	if err != nil || cfg.Width > pageOCRMaxEdge || cfg.Height > pageOCRMaxEdge {
		t.Errorf("unexpected encoded image: %+v, err=%v", cfg, err)
	}
	if textPart.Type != "text" || textPart.Text != wantPrompt {
		t.Errorf("unexpected prompt: %q", textPart.Text)
	}
}

func TestWholePageOCRFactoryAndEndpoint(t *testing.T) {
	suffix := URLSuffix{Chat: "chat/completions", Models: "models"}
	factory := NewModelFactory()
	for _, p := range wholePageTestProviders {
		t.Run(p.providerName, func(t *testing.T) {
			driver, err := factory.CreateModelDriver(p.providerName, map[string]string{"default": "http://example.invalid/v1"}, suffix)
			if err != nil || driver.Name() != p.driverName {
				t.Fatalf("CreateModelDriver(%s) = (%v, %v), want %q", p.providerName, driver, err, p.driverName)
			}
			inst := driver.NewInstance(map[string]string{"default": "http://other.invalid/v1"})
			if inst.Name() != p.driverName {
				t.Fatalf("NewInstance Name() = %q, want %q", inst.Name(), p.driverName)
			}
			resolver, ok := inst.(ImageOCREndpointResolver)
			if !ok {
				t.Fatalf("%s driver must implement ImageOCREndpointResolver", p.providerName)
			}
			custom := "http://ocr.local:8000/v1"
			got, err := resolver.ResolveImageOCREndpoint(&APIConfig{BaseURL: &custom})
			if err != nil || got != custom {
				t.Fatalf("ResolveImageOCREndpoint = (%q, %v), want (%q, nil)", got, err, custom)
			}
		})
	}
}

func TestWholePageOCRListModelsAndConnection(t *testing.T) {
	for _, p := range wholePageTestProviders {
		t.Run(p.providerName, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/models" {
					t.Errorf("path = %q, want /v1/models", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"object":"list","data":[{"id":%q,"object":"model"}]}`, p.modelID)
			}))
			defer srv.Close()

			baseURL := srv.URL + "/v1"
			driver := p.newDriver(URLSuffix{Chat: "chat/completions", Models: "models"})
			driver.setTestHTTPClient(srv.Client())

			models, err := driver.ListModels(t.Context(), &APIConfig{BaseURL: &baseURL})
			if err != nil || len(models) != 1 || models[0].Name != p.modelID || len(models[0].ModelTypes) != 1 || models[0].ModelTypes[0] != "ocr" {
				t.Fatalf("ListModels = (%+v, %v), want single ocr model %q", models, err, p.modelID)
			}
			if err := driver.VerifyOCRConnection(t.Context(), &APIConfig{BaseURL: &baseURL}); err != nil {
				t.Fatalf("VerifyOCRConnection: %v", err)
			}
		})
	}
}

func TestWholePageOCRFileImage(t *testing.T) {
	pngBytes := encodeWholePageTestPNG(t, 2400, 1200)
	for _, p := range wholePageTestProviders {
		t.Run(p.providerName, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assertWholePageChatRequest(t, r, p)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"# Heading\n\nEnergy \\(E=mc^2\\)\n\n<table><tr><td>A</td><td>B</td></tr></table>\n\n<img src=\"images/bbox_10_20_300_400.jpg\" />"}}],"usage":{"prompt_tokens":120,"completion_tokens":45,"total_tokens":165}}`)
			}))
			defer srv.Close()

			baseURL := srv.URL + "/v1"
			apiKey := "secret-key"
			modelName := p.modelID
			driver := p.newDriver(URLSuffix{Chat: "chat/completions", Models: "models"})
			driver.setTestHTTPClient(srv.Client())

			var usage common.ModelUsage
			resp, err := driver.OCRFile(t.Context(), &modelName, pngBytes, nil, &APIConfig{BaseURL: &baseURL, ApiKey: &apiKey}, nil, &usage)
			if err != nil || resp == nil || resp.Text == nil {
				t.Fatalf("OCRFile = (%+v, %v)", resp, err)
			}
			for _, want := range []string{"# Heading", "$E=mc^2$", "<table><tr><td>A</td><td>B</td></tr></table>"} {
				if !strings.Contains(*resp.Text, want) {
					t.Errorf("expected %q in %q", want, *resp.Text)
				}
			}
			const bboxTag = `<img src="images/bbox_10_20_300_400.jpg" />`
			if p.stripsBbox {
				if strings.Contains(*resp.Text, "images/bbox_") {
					t.Errorf("expected synthetic bbox placeholder to be stripped, got %q", *resp.Text)
				}
			} else if !strings.Contains(*resp.Text, bboxTag) {
				t.Errorf("expected %q in %q", bboxTag, *resp.Text)
			}
			if usage.InputTokens != 120 || usage.OutputTokens != 45 || usage.TotalTokens != 165 {
				t.Errorf("usage = %+v, want 120/45/165", usage)
			}
		})
	}
}

func TestWholePageOCRFileGuards(t *testing.T) {
	baseURL := "http://127.0.0.1:8000/v1"
	for _, p := range wholePageTestProviders {
		t.Run(p.providerName, func(t *testing.T) {
			driver := p.newDriver(URLSuffix{Chat: "chat/completions"})
			empty := "   "
			model := p.modelID
			cases := []struct {
				name    string
				model   *string
				content []byte
			}{
				{"missing model name", &empty, []byte("x")},
				{"empty content", &model, nil},
				{"invalid image", &model, []byte("not-an-image")},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if _, err := driver.OCRFile(t.Context(), tc.model, tc.content, nil, &APIConfig{BaseURL: &baseURL}, nil, nil); err == nil {
						t.Fatalf("expected error for %s", tc.name)
					}
				})
			}
		})
	}
}

func TestWholePageOCRRejectsIncompletePage(t *testing.T) {
	bodies := []string{
		`{"choices":[]}`,
		`{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`,
		`{"choices":[{"message":{}}]}`,
	}
	for _, p := range wholePageTestProviders {
		for _, body := range bodies {
			t.Run(p.providerName+"/"+body, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if key := r.Header.Get("Authorization"); key != "" {
						t.Errorf("unexpected credentials: %q", key)
					}
					_, _ = fmt.Fprint(w, body)
				}))
				defer srv.Close()
				driver := p.newDriver(URLSuffix{})
				driver.setTestHTTPClient(srv.Client())
				if text, err := driver.recognizePageForTest(t.Context(), srv.URL, p.modelID, "data:image/png;base64,test", &APIConfig{BaseURL: &srv.URL}, &TokenUsage{}); err == nil || text != "" {
					t.Fatalf("text=%q, err=%v", text, err)
				}
			})
		}
	}
}

func TestWholePageOCRMarkdownPreservesCodeContexts(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "prose and inline code span",
			input: "Use `\\(literal\\)` and `` `\\[block\\]` `` with \\(a+b\\) and \\[c=d\\].",
			want:  "Use `\\(literal\\)` and `` `\\[block\\]` `` with $a+b$ and $$c=d$$.",
		},
		{
			name:  "indented code block with spaces and tab",
			input: "Intro \\(x\\)\n\n    \\(indented\\)\n\t\\[tabbed\\]\n\nOutro \\[y\\]",
			want:  "Intro $x$\n\n    \\(indented\\)\n\t\\[tabbed\\]\n\nOutro $$y$$",
		},
		{
			name:  "blockquoted fenced code",
			input: "> Quote \\(q\\)\n> ```tex\n> \\(literal\\)\n> \\[block\\]\n> ```\n> After \\(r\\)",
			want:  "> Quote $q$\n> ```tex\n> \\(literal\\)\n> \\[block\\]\n> ```\n> After $r$",
		},
		{
			name:  "nested list item still normalizes math",
			input: "- outer\n    - inner \\(x+y\\)",
			want:  "- outer\n    - inner $x+y$",
		},
		{
			name:  "leading indented code block",
			input: "    \\(literal\\)\n\t\\[tabbed\\]\n\nOutro \\(x\\)",
			want:  "    \\(literal\\)\n\t\\[tabbed\\]\n\nOutro $x$",
		},
		{
			name:  "standalone fences and HTML table",
			input: "<table><tr><td>\\(x+y\\)</td></tr></table>\n\n```tex\n\\(fenced\\)\n```\n\n~~~text\n\\[tilde\\]\n~~~",
			want:  "<table><tr><td>$x+y$</td></tr></table>\n\n```tex\n\\(fenced\\)\n```\n\n~~~text\n\\[tilde\\]\n~~~",
		},
	}
	for _, p := range wholePageTestProviders {
		for _, tc := range cases {
			t.Run(p.providerName+"/"+tc.name, func(t *testing.T) {
				if got := p.postProcess(tc.input); got != tc.want {
					t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
				}
			})
		}
	}
}

func TestOvisOCR2MarkdownBboxAndRepeatedTail(t *testing.T) {
	const region = `<img src="images/bbox_10_20_300_400.jpg" />`
	if got := ovisOCR2Markdown(region); got != "" {
		t.Fatalf("figure-only page = %q, want empty string", got)
	}
	mixed := "# Title\n\nEnergy \\(E=mc^2\\)\n\n" + region
	if got := ovisOCR2Markdown(mixed); got != "# Title\n\nEnergy $E=mc^2$" {
		t.Fatalf("mixed page = %q, want %q", got, "# Title\n\nEnergy $E=mc^2$")
	}
	inCode := "Use `" + region + "` in prose.\n\n```html\n" + region + "\n```\n\n" + region
	wantInCode := "Use `" + region + "` in prose.\n\n```html\n" + region + "\n```"
	if got := ovisOCR2Markdown(inCode); got != wantInCode {
		t.Fatalf("bbox in code contexts = %q, want %q", got, wantInCode)
	}

	logs := observePageOCRLogs(t)
	prefix := strings.Repeat("甲乙丙丁", 2000)
	if got := ovisOCR2Markdown(prefix + "\n" + strings.Repeat("数量", 52) + "数"); got != prefix+"\n数量数" {
		t.Fatal("repeated Unicode tail was not collapsed")
	}
	entries := logs.All()
	if len(entries) != 1 || entries[0].Message != "OvisOCR2 collapsed a repeated tail" {
		t.Fatalf("expected OvisOCR2 collapse diagnostic, got %+v", entries)
	}

	const table = "<table><tr><td>某型号</td></tr></table>"
	tables := prefix + "\n" + strings.Repeat(table, 6)
	if got := ovisOCR2Markdown(tables); got != tables {
		t.Errorf("long page retained %d of 6 complete tables", strings.Count(got, table))
	}
}
