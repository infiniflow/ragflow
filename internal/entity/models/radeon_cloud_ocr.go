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
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"ragflow/internal/common"
)

// IsRadeonOCRModelReference reports whether a composite refers to Radeon
// Cloud's dedicated document OCR model rather than one of its chat models.
func IsRadeonOCRModelReference(ref string) bool {
	name, _, provider, err := common.ParseCompositeModelName(ref)
	return err == nil && strings.EqualFold(CatalogProviderName(provider), "Radeon Cloud") &&
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "mineru2.5-pro")
}

// OCRFile sends a PDF or image to Radeon Cloud's dedicated POST /v1/ocr
// endpoint. MinerU2.5-Pro is not served through chat completions.
func (m *RadeonCloudModel) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if modelName == nil || strings.TrimSpace(*modelName) == "" {
		return nil, fmt.Errorf("model name is required")
	}
	remoteURL := ""
	if url != nil {
		remoteURL = strings.TrimSpace(*url)
	}
	if len(content) == 0 && !strings.HasPrefix(remoteURL, "http://") && !strings.HasPrefix(remoteURL, "https://") {
		return nil, fmt.Errorf("file url or content is required")
	}
	ocrSuffix := strings.TrimSpace(m.baseModel.URLSuffix.OCR)
	if ocrSuffix == "" {
		return nil, fmt.Errorf("Radeon Cloud OCR URL suffix is not configured")
	}
	pages, err := mistralOCRPageIndexes(ocrConfig)
	if err != nil {
		return nil, err
	}
	endpoint, err := m.baseModel.EndpointURL(apiConfig, ocrSuffix)
	if err != nil {
		return nil, err
	}

	var document map[string]any
	switch {
	case len(content) == 0 && mistralOCRIsImageURL(remoteURL):
		document = map[string]any{"type": "image_url", "image_url": remoteURL}
	case len(content) == 0:
		document = map[string]any{"type": "document_url", "document_url": remoteURL}
	default:
		mimeType := ocrMIMEType(content)
		dataURL := fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(content))
		if strings.HasPrefix(mimeType, "image/") {
			document = map[string]any{"type": "image_url", "image_url": dataURL}
		} else {
			document = map[string]any{"type": "document_url", "document_url": dataURL}
		}
	}

	payload := map[string]any{
		"model":                strings.TrimSpace(*modelName),
		"document":             document,
		"include_image_base64": false,
	}
	if len(pages) > 0 {
		payload["pages"] = pages
	}

	ctx, cancel := context.WithTimeout(ctx, longOpCallTimeout)
	defer cancel()
	req, err := m.baseModel.newJSONPostRequest(ctx, endpoint, apiConfig, payload)
	if err != nil {
		return nil, err
	}
	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Radeon Cloud OCR: failed to send request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, readErr := readModelErrorBody(resp.Body)
		if readErr != nil {
			return nil, fmt.Errorf("Radeon Cloud OCR failed with status %d; failed to read error response: %w", resp.StatusCode, readErr)
		}
		return nil, &APIStatusError{Status: resp.StatusCode, Body: string(body)}
	}
	body, err := readModelResponseBodyLimited(resp.Body, mistralOCRMaxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("Radeon Cloud OCR: failed to read response: %w", err)
	}
	var result mistralOCRResponse
	if err = json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("Radeon Cloud OCR: failed to parse response: %w", err)
	}
	response, err := result.fileResponse()
	if err != nil {
		return nil, fmt.Errorf("Radeon Cloud OCR: %w", err)
	}
	return response, nil
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver so the OCR
// model can also serve the image parsing workflow.
func (m *RadeonCloudModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
