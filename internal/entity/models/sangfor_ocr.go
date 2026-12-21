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
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"time"

	"ragflow/internal/common"
)

const (
	sangforOCRMaxEdge         = 2048
	sangforOCRDefaultTimeout  = 5 * time.Minute
	sangforOCRMaxSourcePixels = 40_000_000
	sangforOCRPagePrompt      = "\nText Recognition:"
	sangforOCRSystemPrompt    = "You are a helpful assistant."
	sangforOCREndToken        = "<|im_end|>"
)

// SangforOCRModel drives the Sangfor-OCR document parsing model served by the
// OpenAI-compatible vLLM endpoint documented by the model's local deployment
// guide. Each PDF page or standalone image is recognized as a whole page with
// the MinerU-derived model's Text Recognition prompt and returned as Markdown.
type SangforOCRModel struct {
	*VllmModel
}

// NewSangforOCRModel creates a Sangfor-OCR driver.
func NewSangforOCRModel(baseURL map[string]string, urlSuffix URLSuffix) *SangforOCRModel {
	return &SangforOCRModel{VllmModel: NewVllmModel(baseURL, urlSuffix)}
}

func (m *SangforOCRModel) Name() string { return "sangfor-ocr" }

func (m *SangforOCRModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSangforOCRModel(baseURL, m.baseModel.URLSuffix)
}

func (m *SangforOCRModel) ListModels(ctx context.Context, config *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, config)
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
	}
	return models, err
}

func (m *SangforOCRModel) CheckConnection(ctx context.Context, config *APIConfig) error {
	_, err := m.ListModels(ctx, config)
	return err
}

// VerifyOCRConnection verifies the served model catalog without sending a
// one-pixel probe image; the Sangfor model expects full document pages.
func (m *SangforOCRModel) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

// OCRFile recognizes a PDF (selected pages when configured) or a standalone
// image and returns the page Markdown plus one located page block per page.
func (m *SangforOCRModel) OCRFile(ctx context.Context, modelName *string, content []byte, _ *string, apiConfig *APIConfig, options *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if modelName == nil || strings.TrimSpace(*modelName) == "" {
		return nil, fmt.Errorf("Sangfor-OCR requires a served model name")
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("Sangfor-OCR requires image or PDF bytes")
	}
	endpoint, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}
	timeout := sangforOCRDefaultTimeout
	if options != nil && options.Timeout > 0 {
		timeout = options.Timeout
	}

	var total TokenUsage
	recognize := func(page image.Image) (string, error) {
		imageURL, err := ocrImageDataURL(page, sangforOCRMaxEdge)
		if err != nil {
			return "", err
		}
		return m.recognizePage(ctx, endpoint, strings.TrimSpace(*modelName), imageURL, apiConfig, timeout, &total)
	}

	var result *OCRFileResponse
	if ocrMIMEType(content) == "application/pdf" {
		result, err = ocrVisionPDF(ctx, "Sangfor-OCR", sangforOCRMaxEdge, content, options, recognize)
	} else {
		size, _, decodeErr := image.DecodeConfig(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, fmt.Errorf("Sangfor-OCR image: %w", decodeErr)
		}
		if size.Width <= 0 || size.Height <= 0 || size.Width > sangforOCRMaxSourcePixels/size.Height {
			return nil, fmt.Errorf("Sangfor-OCR image dimensions exceed the raster limit: %dx%d", size.Width, size.Height)
		}
		page, _, decodeErr := image.Decode(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, fmt.Errorf("Sangfor-OCR image: %w", decodeErr)
		}
		text, err := recognize(page)
		if err != nil {
			return nil, err
		}
		result = &OCRFileResponse{Text: &text}
	}
	if err != nil {
		return nil, err
	}
	if err := collectModelUsage(modelUsage, &total); err != nil {
		common.Error("Failed to collect Sangfor-OCR usage", err)
	}
	return result, nil
}

func (m *SangforOCRModel) recognizePage(ctx context.Context, endpoint, modelName, imageURL string, apiConfig *APIConfig, timeout time.Duration, total *TokenUsage) (string, error) {
	payload := map[string]any{
		"model": modelName,
		"messages": []map[string]any{
			{"role": "system", "content": sangforOCRSystemPrompt},
			{"role": "user", "content": []map[string]any{
				{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
				{"type": "text", "text": sangforOCRPagePrompt},
			}},
		},
		"temperature":         0,
		"top_p":               0.01,
		"top_k":               1,
		"presence_penalty":    1.0,
		"frequency_penalty":   0.05,
		"repetition_penalty":  1.0,
		"vllm_xargs":          map[string]any{"no_repeat_ngram_size": 100, "debug": false},
		"skip_special_tokens": false,
	}
	body, err := m.baseModel.doRequest(ctx, endpoint, apiConfig, payload, timeout)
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
		return "", fmt.Errorf("Sangfor-OCR response: %w", err)
	}
	if len(response.Choices) == 0 {
		return "", fmt.Errorf("Sangfor-OCR returned no choices")
	}
	choice := response.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "" {
		return "", fmt.Errorf("Sangfor-OCR incomplete page (finish_reason %q)", choice.Finish)
	}
	if choice.Message.Content == nil {
		return "", fmt.Errorf("Sangfor-OCR returned no page content")
	}
	total.PromptTokens += response.Usage.PromptTokens
	total.CompletionTokens += response.Usage.CompletionTokens
	total.TotalTokens += response.Usage.TotalTokens
	content := strings.TrimSuffix(*choice.Message.Content, sangforOCREndToken)
	return strings.TrimSpace(ocrMarkdown(content)), nil
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (m *SangforOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
