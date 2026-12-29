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
	"maps"
	"strings"
	"time"

	"ragflow/internal/common"

	"golang.org/x/image/draw"
)

const (
	wholePageOCRDefaultMaxEdge = 2048
	wholePageOCRMaxSourcePixel = 40_000_000
)

type wholePageOCRSpec struct {
	driverName   string
	displayName  string
	prompt       string
	maxEdge      int
	extraPayload map[string]any
	postProcess  func(string) string
}

// wholePageOCRModel drives OpenAI-compatible whole-page VLM OCR servers
// (such as Xiaomi-OCR-0 and OvisOCR2) over /v1/chat/completions and /v1/models.
type wholePageOCRModel struct {
	*VllmModel
	spec wholePageOCRSpec
}

func newWholePageOCRModel(baseURL map[string]string, urlSuffix URLSuffix, spec wholePageOCRSpec) *wholePageOCRModel {
	return &wholePageOCRModel{
		VllmModel: NewVllmModel(baseURL, urlSuffix),
		spec:      spec,
	}
}

func (m *wholePageOCRModel) Name() string { return m.spec.driverName }

func (m *wholePageOCRModel) NewInstance(urls map[string]string) ModelDriver {
	return newWholePageOCRModel(urls, m.baseModel.URLSuffix, m.spec)
}

func (m *wholePageOCRModel) ListModels(ctx context.Context, config *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, config)
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
	}
	return models, err
}

func (m *wholePageOCRModel) CheckConnection(ctx context.Context, config *APIConfig) error {
	_, err := m.ListModels(ctx, config)
	return err
}

// Verify the serving endpoint without sending the generic one-pixel OCR probe.
func (m *wholePageOCRModel) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

func (m *wholePageOCRModel) OCRFile(ctx context.Context, model *string, content []byte, _ *string, config *APIConfig, options *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, fmt.Errorf("%s requires a served model name", m.spec.displayName)
	}
	endpoint, err := m.baseModel.EndpointURL(config, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	var total TokenUsage
	recognize := func(page image.Image) (string, error) {
		imageURL, err := encodeWholePageOCRImage(page, m.spec.maxEdge)
		if err != nil {
			return "", err
		}
		return m.recognizePage(ctx, endpoint, *model, imageURL, config, &total)
	}
	result, err := m.ocrContent(ctx, content, options, recognize)
	if err != nil {
		return nil, err
	}
	if err := collectModelUsage(usage, &total); err != nil {
		common.Error(fmt.Sprintf("Failed to collect %s usage", m.spec.displayName), err)
	}
	return result, nil
}

func (m *wholePageOCRModel) ocrContent(ctx context.Context, content []byte, options *OCRConfig, recognize func(image.Image) (string, error)) (*OCRFileResponse, error) {
	if ocrMIMEType(content) == "application/pdf" {
		return wholePageOCRPDF(ctx, m.spec.displayName, m.spec.maxEdge, content, options, recognize)
	}
	page, err := decodeBoundedOCRImage(m.spec.displayName, content)
	if err != nil {
		return nil, err
	}
	text, err := recognize(page)
	if err != nil {
		return nil, err
	}
	return &OCRFileResponse{Text: &text}, nil
}

func decodeBoundedOCRImage(provider string, content []byte) (image.Image, error) {
	if len(content) == 0 {
		return nil, fmt.Errorf("%s requires image or PDF bytes", provider)
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("%s image: %w", provider, err)
	}
	// Decode only after bounding the source raster, even when the encoded upload is small.
	if size.Width <= 0 || size.Height <= 0 || size.Width > wholePageOCRMaxSourcePixel/size.Height {
		return nil, fmt.Errorf("%s image dimensions exceed the raster limit: %dx%d", provider, size.Width, size.Height)
	}
	page, _, err := image.Decode(bytes.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("%s image: %w", provider, err)
	}
	return page, nil
}

func encodeWholePageOCRImage(src image.Image, maxEdge int) (string, error) {
	size := src.Bounds().Size()
	if edge := max(size.X, size.Y); edge > maxEdge {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, size.X*maxEdge/edge), max(1, size.Y*maxEdge/edge)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, src); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()), nil
}

func (m *wholePageOCRModel) buildPagePayload(model, imageURL string) map[string]any {
	payload := map[string]any{
		"model": model,
		"messages": []Message{{Role: "user", Content: []map[string]any{
			{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
			{"type": "text", "text": m.spec.prompt},
		}}},
		"temperature": 0,
		"max_tokens":  4096,
	}
	maps.Copy(payload, m.spec.extraPayload)
	return payload
}

func (m *wholePageOCRModel) recognizePage(ctx context.Context, endpoint, model, imageURL string, config *APIConfig, total *TokenUsage) (string, error) {
	body, err := m.baseModel.doRequest(ctx, endpoint, config, m.buildPagePayload(model, imageURL), 5*time.Minute)
	if err != nil {
		return "", err
	}
	content, usage, err := parseWholePageOCRResponse(m.spec.displayName, body)
	if err != nil {
		return "", err
	}
	total.PromptTokens += usage.PromptTokens
	total.CompletionTokens += usage.CompletionTokens
	total.TotalTokens += usage.TotalTokens
	if m.spec.postProcess != nil {
		return m.spec.postProcess(content), nil
	}
	return content, nil
}

func parseWholePageOCRResponse(provider string, body []byte) (string, TokenUsage, error) {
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
		return "", TokenUsage{}, fmt.Errorf("%s response: %w", provider, err)
	}
	if len(response.Choices) == 0 {
		return "", TokenUsage{}, fmt.Errorf("%s returned no choices", provider)
	}
	choice := response.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "" {
		return "", TokenUsage{}, fmt.Errorf("%s incomplete page (finish_reason %q)", provider, choice.Finish)
	}
	if choice.Message.Content == nil {
		return "", TokenUsage{}, fmt.Errorf("%s returned no page content", provider)
	}
	return *choice.Message.Content, response.Usage, nil
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (m *wholePageOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
