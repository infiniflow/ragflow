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

package parser

import (
	"context"
	"fmt"
	"strings"

	"ragflow/internal/common"
)

// parsePDFWithOXR submits a PDF to OXR-1.0's SoMark-compatible parsing API
// and converts the task result into parser output. Explicit tenant
// configuration never borrows a global endpoint or key.
func parsePDFWithOXR(ctx context.Context, filename string, data []byte, parser *PDFParser) ParseResult {
	if len(data) == 0 {
		return emptyPDFResult(filename)
	}
	baseURL := strings.TrimSpace(parser.OXRBaseURL)
	if baseURL == "" && !parser.UseTenantModelConfig {
		baseURL = strings.TrimSpace(common.GetEnv(common.EnvOXRBaseURL))
	}
	if baseURL == "" {
		return ParseResult{Err: fmt.Errorf("parser: OXR requires oxr_base_url or OXR_BASE_URL")}
	}
	apiKey := parser.OXRAPIKey
	if strings.TrimSpace(apiKey) == "" && !parser.UseTenantModelConfig {
		apiKey = strings.TrimSpace(common.GetEnv(common.EnvOXRAPIKey))
	}
	baseURL = strings.TrimRight(baseURL, "/")
	taskID, err := oxrSubmit(ctx, baseURL, filename, data, parser, apiKey)
	if err != nil {
		return ParseResult{Err: err}
	}
	result, err := oxrPoll(ctx, baseURL, taskID, apiKey)
	if err != nil {
		return ParseResult{Err: err}
	}
	items, pageCount, warnings := documentParseItems("OXR", ctx, result, parser.OXRKeepHeaderFooter, soMarkPagePointSizes(data))
	if err := ctx.Err(); err != nil {
		return ParseResult{Err: err}
	}
	if len(items) == 0 {
		return ParseResult{Err: fmt.Errorf("parser: OXR returned no usable blocks")}
	}
	parsed := pdfItemsToResult(filename, items, pageCount)
	parsed.Warnings = warnings
	return parsed
}
