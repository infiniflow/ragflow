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
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"

	"ragflow/internal/common"
)

// A lost response after the upload started cannot tell us whether the
// provider accepted the document. Failures before writing remain retryable.
func submitPaddleOCR(client *http.Client, req *http.Request) ([]byte, error) {
	var started atomic.Bool
	trace := &httptrace.ClientTrace{WroteHeaders: func() { started.Store(true) }}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err != nil {
		if started.Load() {
			return nil, fmt.Errorf("%w: %w", ErrPaddleOCRNoReplay, err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		status := &APIStatusError{Status: resp.StatusCode, Body: readErrorBody(resp.Body)}
		// Only a direct refusal by this member permits another submission.
		// A gateway error or a failed redirect target can follow acceptance.
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
			http.StatusTooManyRequests, http.StatusServiceUnavailable:
			if resp.Request != nil && resp.Request.Response == nil {
				return nil, status
			}
		}
		return nil, fmt.Errorf("%w: %w", ErrPaddleOCRNoReplay, status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to read response body: %w", ErrPaddleOCRNoReplay, err)
	}
	return body, nil
}

// paddleOCRCallTimeout returns the deadline for one OCR call: the caller's
// timeout when set, otherwise the shared long-operation default.
func paddleOCRCallTimeout(ocrConfig *OCRConfig) time.Duration {
	if ocrConfig != nil && ocrConfig.Timeout > 0 {
		return ocrConfig.Timeout
	}
	return longOpCallTimeout
}

// paddleOCRDetectFileType determines the input file type code expected by
// the PaddleX layout parsing endpoint: 0 for PDF, 1 for images.
func paddleOCRDetectFileType(content []byte, fileURL *string) int {
	if bytes.HasPrefix(content, []byte("%PDF")) {
		return 0
	}
	if fileURL != nil && *fileURL != "" {
		clean := strings.ToLower(strings.Split(*fileURL, "?")[0])
		if strings.HasSuffix(clean, ".pdf") {
			return 0
		}
	}
	return 1
}

// paddleOCRConfigFromAPIKey parses the tenant PaddleOCR api_key payload:
// the api_key can be a JSON object carrying the server endpoint and access token,
// either with lower-case keys or upper-case env-style keys, optionally nested
// under an "api_key" key. A non-JSON api_key (such as the PaddleOCR.local plain
// bearer token) yields zero values and the caller falls back to plain-text semantics.
// base_url prefers paddleocr_base_url over paddleocr_api_url.
func paddleOCRConfigFromAPIKey(apiKey string) (baseURL, accessToken string) {
	if strings.TrimSpace(apiKey) == "" {
		return "", ""
	}
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(apiKey), &raw); err != nil {
		return "", ""
	}
	if nested, ok := raw["api_key"].(map[string]interface{}); ok {
		raw = nested
	}
	get := func(key string) string {
		for _, k := range []string{key, strings.ToUpper(key)} {
			if value, _ := raw[k].(string); strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	baseURL = get("paddleocr_base_url")
	if baseURL == "" {
		baseURL = get("paddleocr_api_url")
	}
	return baseURL, get("paddleocr_access_token")
}

// paddleOCRResolvedAPIConfig resolves the wire config for the PaddleOCR
// drivers: the bearer token comes from the api_key JSON payload when present,
// and the base url falls back from the instance field through the payload to
// the PADDLEOCR_BASE_URL / PADDLEOCR_API_URL env vars. A plain-text api_key
// passes through untouched; an empty base url is left for the driver's catalog
// default.
func paddleOCRResolvedAPIConfig(apiConfig *APIConfig) *APIConfig {
	if apiConfig == nil {
		return nil
	}
	apiKey := ""
	if apiConfig.ApiKey != nil {
		apiKey = *apiConfig.ApiKey
	}
	baseURL := ""
	if apiConfig.BaseURL != nil {
		baseURL = strings.TrimSpace(*apiConfig.BaseURL)
	}
	keyBaseURL, keyAccessToken := paddleOCRConfigFromAPIKey(apiKey)
	if keyAccessToken != "" {
		apiKey = keyAccessToken
	}
	if baseURL == "" {
		baseURL = keyBaseURL
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(common.GetEnv(common.EnvPaddleOCRBaseUrl))
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(common.GetEnv(common.EnvPaddleOCRAPIURL))
	}
	return &APIConfig{ApiKey: &apiKey, Region: apiConfig.Region, BaseURL: &baseURL}
}
