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

//go:build cgo

package models

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
	"ragflow/internal/utility"
)

const teleOCRPDFMaxEdge = 4096

func teleOCRPDF(ctx context.Context, content []byte, options *OCRConfig, recognize func(image.Image) (*OCRPage, []string, error)) (*OCRFileResponse, error) {
	_, count, err := pdfium.PageSizes(ctx, content, nil)
	if err != nil {
		return nil, err
	}
	var indexes []int
	for i := 0; i < count; i++ {
		if options == nil || utility.PDFPageInRanges(options.Pages, i+1) {
			indexes = append(indexes, i)
		}
	}
	if len(indexes) == 0 {
		return nil, fmt.Errorf("TeleOCR: no PDF pages selected")
	}
	sizes, _, err := pdfium.PageSizes(ctx, content, indexes)
	if err != nil {
		return nil, err
	}
	response := &OCRFileResponse{}
	var texts []string
	for _, i := range indexes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		size := sizes[i]
		dpi := math.Min(200, 72*teleOCRPDFMaxEdge/math.Max(size[0], size[1]))
		page, err := pdfium.RenderPage(content, i, dpi)
		if err != nil {
			return nil, fmt.Errorf("TeleOCR render page %d: %w", i+1, err)
		}
		ocrPage, warnings, err := recognize(page)
		if err != nil {
			return nil, fmt.Errorf("TeleOCR page %d: %w", i+1, err)
		}
		ocrPage.Index = i
		response.Pages = append(response.Pages, *ocrPage)
		response.Warnings = append(response.Warnings, warnings...)
		texts = append(texts, teleOCRPageText(ocrPage))
	}
	markdown := strings.Join(texts, "\n\n")
	response.Text = &markdown
	return response, nil
}
