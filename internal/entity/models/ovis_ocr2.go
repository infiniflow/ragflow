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
	_ "image/jpeg"
	"image/png"
	"regexp"
	"strings"
	"time"

	"ragflow/internal/common"

	"golang.org/x/image/draw"
)

const ovisOCR2MaxEdge = 2048

// The whole-page prompt from OvisOCR2's reference inference pipeline.
const ovisOCR2PagePrompt = `Extract all readable content from the image in natural human reading order and output the result as a single Markdown document. For charts or images, represent them using an HTML image tag: <img src="images/bbox_{left}_{top}_{right}_{bottom}.jpg" />, where left, top, right, bottom are bounding box coordinates scaled to [0, 1000). Format formulas as LaTeX. Format tables as HTML: <table>...</table>. Transcribe all other text as standard Markdown. Preserve the original text without translation or paraphrasing.`

var (
	ovisOCR2DisplayMath = regexp.MustCompile(`(?s)\\\[(.*?)\\\]`)
	ovisOCR2InlineMath  = regexp.MustCompile(`(?s)\\\((.*?)\\\)`)
)

type ovisOCR2Model struct {
	*VllmModel
}

func (m *ovisOCR2Model) Name() string { return "ovisocr2" }

func (m *ovisOCR2Model) NewInstance(urls map[string]string) ModelDriver {
	return &ovisOCR2Model{NewVllmModel(urls, m.baseModel.URLSuffix)}
}

func (m *ovisOCR2Model) ListModels(ctx context.Context, config *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, config)
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
	}
	return models, err
}

func (m *ovisOCR2Model) CheckConnection(ctx context.Context, config *APIConfig) error {
	_, err := m.ListModels(ctx, config)
	return err
}

// Verify the serving endpoint without sending the generic one-pixel OCR probe.
func (m *ovisOCR2Model) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

func (m *ovisOCR2Model) OCRFile(ctx context.Context, model *string, content []byte, _ *string, config *APIConfig, options *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, fmt.Errorf("OvisOCR2 requires a served model name")
	}
	endpoint, err := m.baseModel.EndpointURL(config, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	var total TokenUsage
	recognize := func(page image.Image) (string, error) {
		imageURL, err := ovisOCR2ImageURL(page)
		if err != nil {
			return "", err
		}
		return m.recognizePage(ctx, endpoint, *model, imageURL, config, &total)
	}
	var result *OCRFileResponse
	if ocrMIMEType(content) == "application/pdf" {
		result, err = ovisOCR2PDF(ctx, content, options, recognize)
	} else {
		if len(content) == 0 {
			return nil, fmt.Errorf("OvisOCR2 requires image or PDF bytes")
		}
		size, _, decodeErr := image.DecodeConfig(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, fmt.Errorf("OvisOCR2 image: %w", decodeErr)
		}
		// Decode only after bounding the source raster, even when the encoded upload is small.
		const maxSourcePixels = 40_000_000
		if size.Width <= 0 || size.Height <= 0 || size.Width > maxSourcePixels/size.Height {
			return nil, fmt.Errorf("OvisOCR2 image dimensions exceed the raster limit: %dx%d", size.Width, size.Height)
		}
		page, _, decodeErr := image.Decode(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, fmt.Errorf("OvisOCR2 image: %w", decodeErr)
		}
		var text string
		text, err = recognize(page)
		result = &OCRFileResponse{Text: &text}
	}
	if err != nil {
		return nil, err
	}
	if err := collectModelUsage(usage, &total); err != nil {
		common.Error("Failed to collect OvisOCR2 usage", err)
	}
	return result, nil
}

func ovisOCR2ImageURL(src image.Image) (string, error) {
	size := src.Bounds().Size()
	if edge := max(size.X, size.Y); edge > ovisOCR2MaxEdge {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, size.X*ovisOCR2MaxEdge/edge), max(1, size.Y*ovisOCR2MaxEdge/edge)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, src); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()), nil
}

func (m *ovisOCR2Model) recognizePage(ctx context.Context, endpoint, model, imageURL string, config *APIConfig, total *TokenUsage) (string, error) {
	payload := map[string]any{
		"model": model,
		"messages": []Message{{Role: "user", Content: []map[string]any{
			{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
			{"type": "text", "text": ovisOCR2PagePrompt},
		}}},
		"temperature": 0,
		"max_tokens":  4096,
	}
	body, err := m.baseModel.doRequest(ctx, endpoint, config, payload, 5*time.Minute)
	if err != nil {
		return "", err
	}
	var response struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage TokenUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return "", fmt.Errorf("OvisOCR2 response: %w", err)
	}
	if len(response.Choices) == 0 {
		return "", fmt.Errorf("OvisOCR2 returned no choices")
	}
	choice := response.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "" {
		return "", fmt.Errorf("OvisOCR2 incomplete page (finish_reason %q)", choice.Finish)
	}
	if choice.Message.Content == nil {
		return "", fmt.Errorf("OvisOCR2 returned no page content")
	}
	total.PromptTokens += response.Usage.PromptTokens
	total.CompletionTokens += response.Usage.CompletionTokens
	total.TotalTokens += response.Usage.TotalTokens
	return ovisOCR2Markdown(*choice.Message.Content), nil
}

// ovisOCR2Markdown normalizes LaTeX delimiters outside fenced code blocks while
// keeping fenced code, HTML tables, and standard Markdown intact.
func ovisOCR2Markdown(text string) string {
	lines := strings.Split(text, "\n")
	var out []string
	var fence string
	for i := 0; i < len(lines); {
		line := strings.TrimSpace(lines[i])
		if fence == "" && ovisOCR2CodeFence(line) {
			fence = line[:len(line)-len(strings.TrimLeft(line, line[:1]))]
			out = append(out, lines[i])
			i++
			continue
		}
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			out = append(out, lines[i])
			i++
			continue
		}
		start := i
		for i++; i < len(lines); i++ {
			if ovisOCR2CodeFence(strings.TrimSpace(lines[i])) {
				break
			}
		}
		prose := strings.Join(lines[start:i], "\n")
		out = append(out, ovisOCR2MathDelimiters(prose))
	}
	return strings.Join(out, "\n")
}

func ovisOCR2CodeFence(line string) bool {
	return strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~")
}

func ovisOCR2MathDelimiters(text string) string {
	text = ovisOCR2DisplayMath.ReplaceAllString(text, "$$$$$1$$$$")
	return ovisOCR2InlineMath.ReplaceAllString(text, "$$${1}$$")
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (m *ovisOCR2Model) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
