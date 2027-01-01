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
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"maps"
	"net/http"
	"strings"
	"time"

	"ragflow/internal/common"

	"golang.org/x/image/draw"
)

const pageOCRMaxEdge = 2048

// pageOCRModel sends one bounded page image per chat completion. Providers
// supply their own inference settings and Markdown conversion.
type pageOCRModel struct {
	*VllmModel
	provider       string
	prompt         string
	settings       map[string]any
	markdown       func(string) string
	collectUsage   func(*common.ModelUsage, *TokenUsage) error
	sameOriginOnly bool
}

func (m *pageOCRModel) Name() string { return strings.ToLower(m.provider) }

// Only OvisOCR3 opts into local input rejection. A per-member timeout
// remains eligible for failover, even if it occurred while opening a PDF.
func pageOCRInputError(provider string, err error) error {
	if provider != "OvisOCR3" || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return &localInputError{err}
}

func (m *pageOCRModel) NewInstance(urls map[string]string) ModelDriver {
	instance := *m
	instance.VllmModel = NewVllmModel(urls, m.baseModel.URLSuffix)
	return &instance
}

func (m *pageOCRModel) ListModels(ctx context.Context, config *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, config)
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
	}
	return models, err
}

func (m *pageOCRModel) OCRFile(ctx context.Context, model *string, content []byte, _ *string, config *APIConfig, options *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, fmt.Errorf("%s requires a served model name", m.provider)
	}
	endpoint, err := m.baseModel.EndpointURL(config, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	if options != nil && options.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options.Timeout)
		defer cancel()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var total TokenUsage
	recognize := func(page image.Image) (string, error) {
		imageURL, err := pageOCRImageURL(page)
		if err != nil {
			return "", pageOCRInputError(m.provider, err)
		}
		return m.recognizePage(ctx, endpoint, *model, imageURL, config, &total)
	}
	var result *OCRFileResponse
	if ocrMIMEType(content) == "application/pdf" {
		result, err = recognizePDFPages(ctx, m.provider, content, options, recognize)
	} else {
		page, decodeErr := m.decodeImage(content)
		if decodeErr != nil {
			return nil, pageOCRInputError(m.provider, decodeErr)
		}
		var text string
		text, err = recognize(page)
		result = &OCRFileResponse{Text: &text}
	}
	// Report once per document, even if a later page failed.
	if usage != nil && total != (TokenUsage{}) {
		if usageErr := m.collectUsage(usage, &total); usageErr != nil {
			common.Error("Failed to collect "+m.provider+" usage", usageErr)
		}
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (m *pageOCRModel) decodeImage(content []byte) (image.Image, error) {
	if len(content) == 0 {
		return nil, fmt.Errorf("%s requires image or PDF bytes", m.provider)
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("%s image: %w", m.provider, err)
	}
	// Decode only after bounding the source raster, even when the encoded upload is small.
	const maxSourcePixels = 40_000_000
	if size.Width <= 0 || size.Height <= 0 || size.Width > maxSourcePixels/size.Height {
		return nil, fmt.Errorf("%s image dimensions exceed the raster limit: %dx%d", m.provider, size.Width, size.Height)
	}
	page, _, err := image.Decode(bytes.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("%s image: %w", m.provider, err)
	}
	return page, nil
}

func pageOCRImageURL(src image.Image) (string, error) {
	size := src.Bounds().Size()
	if edge := max(size.X, size.Y); edge > pageOCRMaxEdge {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, size.X*pageOCRMaxEdge/edge), max(1, size.Y*pageOCRMaxEdge/edge)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, src); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()), nil
}

func (m *pageOCRModel) recognizePage(ctx context.Context, endpoint, model, imageURL string, config *APIConfig, total *TokenUsage) (string, error) {
	payload := maps.Clone(m.settings)
	payload["model"] = model
	payload["messages"] = []Message{{Role: "user", Content: []map[string]any{
		{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
		{"type": "text", "text": m.prompt},
	}}}
	payload["chat_template_kwargs"] = map[string]bool{"enable_thinking": false}
	// Both the page and its transcription are private. Providers may also
	// echo document content in an HTTP error.
	base := m.baseModel
	base.hideAPIErrorBody = true
	if m.sameOriginOnly {
		// A 307 or 308 can replay the page even on a keyless endpoint.
		client := *base.httpClient
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) == 0 || len(via) >= 10 || !sameURLOrigin(req.URL, via[0].URL) {
				return http.ErrUseLastResponse
			}
			return nil
		}
		base.httpClient = &client
	}
	body, err := base.doRequest(common.WithoutProviderLogging(ctx), endpoint, config, payload, 5*time.Minute)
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
		return "", fmt.Errorf("%s response: %w", m.provider, err)
	}
	// A provider can charge for a response even if the page is unusable.
	total.PromptTokens += response.Usage.PromptTokens
	total.CompletionTokens += response.Usage.CompletionTokens
	total.TotalTokens += response.Usage.TotalTokens
	if len(response.Choices) == 0 {
		return "", fmt.Errorf("%s returned no choices", m.provider)
	}
	choice := response.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "" {
		return "", fmt.Errorf("%s incomplete page (finish_reason %q)", m.provider, choice.Finish)
	}
	if choice.Message.Content == nil {
		return "", fmt.Errorf("%s returned no page content", m.provider)
	}
	return m.markdown(*choice.Message.Content), nil
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (m *pageOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
