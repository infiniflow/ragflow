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

func xiaomiOCRPDF(ctx context.Context, content []byte, options *OCRConfig, recognize func(image.Image) (string, error)) (*OCRFileResponse, error) {
	return renderPageOCRPDF(ctx, content, options, "XiaomiOCR", xiaomiOCRMaxEdge, recognize)
}

func ovisOCR2PDF(ctx context.Context, content []byte, options *OCRConfig, recognize func(image.Image) (string, error)) (*OCRFileResponse, error) {
	return renderPageOCRPDF(ctx, content, options, "OvisOCR2", ovisOCR2MaxEdge, recognize)
}

func renderPageOCRPDF(ctx context.Context, content []byte, options *OCRConfig, label string, maxEdge int, recognize func(image.Image) (string, error)) (*OCRFileResponse, error) {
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
		return nil, fmt.Errorf("%s: no PDF pages selected", label)
	}
	sizes, _, err := pdfium.PageSizes(ctx, content, indexes)
	if err != nil {
		return nil, err
	}
	var pages []OCRPage
	var texts []string
	for _, i := range indexes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		size := sizes[i]
		// Bound the bitmap at render time, before allocating memory for large sheets.
		dpi := math.Min(150, 72*float64(maxEdge)/math.Max(size[0], size[1]))
		page, err := pdfium.RenderPage(content, i, dpi)
		if err != nil {
			return nil, fmt.Errorf("%s render page %d: %w", label, i+1, err)
		}
		text, err := recognize(page)
		if err != nil {
			return nil, fmt.Errorf("%s page %d: %w", label, i+1, err)
		}
		texts = append(texts, text)
		// The model gives reading order for the page, without region coordinates.
		pages = append(pages, OCRPage{Index: i, KeepPagePosition: true, Blocks: []OCRBlock{{Text: text}}})
	}
	markdown := strings.Join(texts, "\n\n")
	return &OCRFileResponse{Text: &markdown, Pages: pages}, nil
}
