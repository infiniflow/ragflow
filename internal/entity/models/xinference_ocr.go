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
	"image/png"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"ragflow/internal/common"
)

func (x *XinferenceModel) ResolveImageOCREndpoint(config *APIConfig) (string, error) {
	return x.baseModel.GetBaseURL(config)
}

// OCRFile sends the served model UID and one image per request. Xinference
// merges a PDF into one string, so render selected pages here to keep citations.
func (x *XinferenceModel) OCRFile(ctx context.Context, model *string, content []byte, _ *string, config *APIConfig, options *OCRConfig, _ *common.ModelUsage) (*OCRFileResponse, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, fmt.Errorf("Xinference OCR requires a model UID")
	}
	if x.baseModel.URLSuffix.OCR == "" {
		return nil, fmt.Errorf("xinference: no OCR URL suffix configured")
	}
	endpoint, err := x.baseModel.EndpointURL(config, x.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}
	timeout := nonStreamCallTimeout
	if options != nil && options.Timeout > 0 {
		timeout = options.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	switch ocrMIMEType(content) {
	case "application/pdf":
		return recognizePDFPages(ctx, x.Name(), content, options, func(page image.Image) (string, error) {
			var buf bytes.Buffer
			if err := png.Encode(&buf, page); err != nil {
				return "", err
			}
			return x.recognizeImage(ctx, endpoint, *model, buf.Bytes(), config)
		})
	case "image/png", "image/jpeg":
		text, err := x.recognizeImage(ctx, endpoint, *model, content, config)
		if err != nil {
			return nil, err
		}
		return &OCRFileResponse{Text: &text}, nil
	default:
		return nil, fmt.Errorf("Xinference OCR requires PNG, JPEG or PDF bytes")
	}
}

func (x *XinferenceModel) recognizeImage(ctx context.Context, endpoint, model string, data []byte, config *APIConfig) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("model", model); err != nil {
		return "", err
	}
	file, err := form.CreateFormFile("image", "image")
	if err != nil {
		return "", err
	}
	if _, err := file.Write(data); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	x.baseModel.applyAuth(req, config)
	res, err := x.baseModel.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("Xinference OCR request: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", &APIStatusError{
			Status:     res.StatusCode,
			RetryAfter: retryAfterHeader(res.Header.Get("Retry-After"), time.Now()),
			hideBody:   true,
		}
	}
	payload, err := readModelResponseBody(res.Body)
	if err != nil {
		return "", err
	}
	var text *string
	if err := json.Unmarshal(payload, &text); err != nil || text == nil {
		return "", fmt.Errorf("Xinference OCR expected a JSON string")
	}
	return *text, nil
}
