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
	_ "image/jpeg"
	"image/png"
	"strings"
	"time"

	"ragflow/internal/common"

	"golang.org/x/image/draw"
)

const ovisOCR3MaxEdge = 2880

// OvisOCR3Model drives the ATH-MaaS/OvisOCR3 document parsing model through
// an OpenAI-compatible chat completions endpoint.
type OvisOCR3Model struct {
	*VllmModel
}

// NewOvisOCR3Model creates an OvisOCR3 driver.
func NewOvisOCR3Model(baseURL map[string]string, urlSuffix URLSuffix) *OvisOCR3Model {
	return &OvisOCR3Model{NewVllmModel(baseURL, urlSuffix)}
}

func (m *OvisOCR3Model) Name() string { return "ovisocr3" }

func (m *OvisOCR3Model) NewInstance(urls map[string]string) ModelDriver {
	return NewOvisOCR3Model(urls, m.baseModel.URLSuffix)
}

func (m *OvisOCR3Model) ListModels(ctx context.Context, config *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, config)
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
	}
	return models, err
}

func (m *OvisOCR3Model) CheckConnection(ctx context.Context, config *APIConfig) error {
	_, err := m.ListModels(ctx, config)
	return err
}

// VerifyOCRConnection validates the serving endpoint without sending a probe
// image, because OvisOCR3 bills every image it parses.
func (m *OvisOCR3Model) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

func (m *OvisOCR3Model) OCRFile(ctx context.Context, model *string, content []byte, remoteURL *string, config *APIConfig, options *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, ovisOCR3PageError("requires a served model name")
	}
	endpoint, err := m.baseModel.EndpointURL(config, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	var total TokenUsage
	recognize := func(page image.Image) (string, error) {
		imageURL, err := ovisOCR3ImageURL(page)
		if err != nil {
			return "", err
		}
		return m.recognizePage(ctx, endpoint, *model, imageURL, config, &total)
	}

	var result *OCRFileResponse
	switch {
	case len(content) == 0 && remoteURL != nil && strings.TrimSpace(*remoteURL) != "":
		text, err := m.recognizePage(ctx, endpoint, *model, strings.TrimSpace(*remoteURL), config, &total)
		if err != nil {
			return nil, err
		}
		result = &OCRFileResponse{Text: &text}
	case ocrMIMEType(content) == "application/pdf":
		result, err = ovisOCR3PDF(ctx, content, options, recognize)
	case len(content) == 0:
		return nil, ovisOCR3PageError("requires image or PDF bytes")
	default:
		size, _, decodeErr := image.DecodeConfig(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, ovisOCR3PageError("image: %v", decodeErr)
		}
		// Decode only after bounding the source raster, even when the encoded upload is small.
		const maxSourcePixels = 40_000_000
		if size.Width <= 0 || size.Height <= 0 || size.Width > maxSourcePixels/size.Height {
			return nil, ovisOCR3PageError("image dimensions exceed the raster limit: %dx%d", size.Width, size.Height)
		}
		page, _, decodeErr := image.Decode(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, ovisOCR3PageError("image: %v", decodeErr)
		}
		var text string
		text, err = recognize(page)
		result = &OCRFileResponse{Text: &text}
	}
	if err != nil {
		return nil, err
	}
	if err := collectModelUsage(usage, &total); err != nil {
		common.Error("Failed to collect OvisOCR3 usage", err)
	}
	return result, nil
}

func ovisOCR3ImageURL(src image.Image) (string, error) {
	size := src.Bounds().Size()
	if edge := max(size.X, size.Y); edge > ovisOCR3MaxEdge {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, size.X*ovisOCR3MaxEdge/edge), max(1, size.Y*ovisOCR3MaxEdge/edge)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, src); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()), nil
}

func (m *OvisOCR3Model) recognizePage(ctx context.Context, endpoint, model, imageURL string, config *APIConfig, total *TokenUsage) (string, error) {
	payload := map[string]any{
		"model": model, "messages": []Message{{Role: "user", Content: []map[string]any{
			{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
			{"type": "text", "text": ovisOCR3PagePrompt},
		}}},
		"temperature": 0, "max_tokens": 16384,
		"chat_template_kwargs": map[string]bool{"enable_thinking": false},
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
		return "", ovisOCR3PageError("response: %v", err)
	}
	if len(response.Choices) == 0 {
		return "", ovisOCR3PageError("returned no choices")
	}
	choice := response.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "" {
		return "", ovisOCR3PageError("incomplete page (finish_reason %q)", choice.Finish)
	}
	if choice.Message.Content == nil {
		return "", ovisOCR3PageError("returned no page content")
	}
	total.PromptTokens += response.Usage.PromptTokens
	total.CompletionTokens += response.Usage.CompletionTokens
	total.TotalTokens += response.Usage.TotalTokens
	return ovisOCR3Markdown(*choice.Message.Content), nil
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (m *OvisOCR3Model) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
