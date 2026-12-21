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
	"math"
	"strings"

	"ragflow/internal/common"
)

// KiOCRModel drives Ki-OCR's self-hosted document parsing service. Ki-OCR is
// derived from SoMark OXR and serves the same asynchronous parse protocol,
// with two differences the adapter handles: its API requires an api_key form
// field even when the self-hosted server checks no credential, and its JSON
// block output is projected to OCRFileResponse pages for the PDF parser while
// keeping the flattened text used by image OCR.
type KiOCRModel struct {
	*SoMarkModel
}

func NewKiOCRModel(baseURL map[string]string, urlSuffix URLSuffix) *KiOCRModel {
	return &KiOCRModel{SoMarkModel: newSoMarkModel(baseURL, urlSuffix, "ki-ocr", true)}
}

func (k *KiOCRModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewKiOCRModel(baseURL, k.baseModel.URLSuffix)
}

func (k *KiOCRModel) OCRFile(ctx context.Context, modelName *string, content []byte, fileURL *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	result, err := k.SoMarkModel.runOCR(ctx, modelName, content, apiConfig)
	if err != nil {
		return nil, err
	}
	return kiOCRResponse(result), nil
}

func kiOCRResponse(result map[string]any) *OCRFileResponse {
	outputs, _ := result["outputs"].(map[string]any)
	text, _ := outputs["markdown"].(string)
	text = strings.TrimSpace(text)
	if text == "" {
		text = soMarkMarkdown(result)
	}
	response := &OCRFileResponse{Text: &text}

	jsonPayload, _ := outputs["json"].(map[string]any)
	pagesRaw, _ := jsonPayload["pages"].([]any)
	if len(pagesRaw) == 0 {
		return response
	}
	response.Pages = make([]OCRPage, 0, len(pagesRaw))
	for pageIndex, pageRaw := range pagesRaw {
		pageMap, ok := pageRaw.(map[string]any)
		if !ok {
			continue
		}
		page := OCRPage{Index: pageIndex}
		if index, ok := kiOCRPageIndex(pageMap["page_num"]); ok {
			page.Index = index
		}
		if size, ok := pageMap["page_size"].(map[string]any); ok {
			if width, ok := positiveOCRNumber(size["w"]); ok {
				page.Width = width
			}
			if height, ok := positiveOCRNumber(size["h"]); ok {
				page.Height = height
			}
		}
		blocksRaw, _ := pageMap["blocks"].([]any)
		for _, rawBlock := range blocksRaw {
			blockMap, ok := rawBlock.(map[string]any)
			if !ok {
				continue
			}
			blockType := strings.ToLower(strings.TrimSpace(soMarkStringValue(blockMap["type"])))
			switch blockType {
			case "cate", "cate_item", "blank":
				continue
			}
			label := blockType
			switch blockType {
			case "title":
				if int(soMarkNumberValue(blockMap["title_level"])) <= 1 {
					label = "doc_title"
				} else {
					label = "paragraph_title"
				}
			case "equation":
				label = "formula"
			case "":
				label = "text"
			}
			block := OCRBlock{
				Text:  soMarkStringValue(blockMap["content"]),
				Label: label,
			}
			if box, ok := kiOCRBlockBox(blockMap["bbox"]); ok {
				block.BBox = box
			}
			page.Blocks = append(page.Blocks, block)
		}
		response.Pages = append(response.Pages, page)
	}
	return response
}

func kiOCRPageIndex(raw any) (int, bool) {
	value, ok := common.ToFloat(raw)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value != math.Trunc(value) || value > float64(math.MaxInt32) {
		return 0, false
	}
	return int(value), true
}

func positiveOCRNumber(raw any) (float64, bool) {
	value, ok := common.ToFloat(raw)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return 0, false
	}
	return value, true
}

func kiOCRBlockBox(raw any) ([]float64, bool) {
	var values []any
	switch box := raw.(type) {
	case []any:
		values = box
	case []float64:
		values = make([]any, len(box))
		for i := range box {
			values[i] = box[i]
		}
	default:
		return nil, false
	}
	if len(values) != 4 {
		return nil, false
	}
	coords := make([]float64, 4)
	for i, value := range values {
		number, ok := common.ToFloat(value)
		if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, false
		}
		coords[i] = number
	}
	x0, y0, x1, y1 := coords[0], coords[1], coords[2], coords[3]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x1 <= x0 || y1 <= y0 {
		return nil, false
	}
	return []float64{x0, y0, x1, y1}, true
}
