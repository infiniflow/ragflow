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
	"bytes"
	"context"
	"fmt"
	"image/png"
	"math"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
	"ragflow/internal/utility"
)

func youtuParsingOmniPDFPages(ctx context.Context, content []byte, options *OCRConfig, recognize func([]byte, int) (*youtuParsingOmniDocumentPage, error)) ([]*youtuParsingOmniDocumentPage, error) {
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
		return nil, fmt.Errorf("Youtu-Parsing-Omni: no PDF pages selected")
	}
	sizes, _, err := pdfium.PageSizes(ctx, content, indexes)
	if err != nil {
		return nil, err
	}
	pages := make([]*youtuParsingOmniDocumentPage, 0, len(indexes))
	for _, i := range indexes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		size := sizes[i]
		edge := math.Max(size[0], size[1])
		dpi := 150.0
		if edge > 0 {
			dpi = math.Min(150, 72*youtuParsingOmniMaxImageEdge/edge)
		}
		rendered, err := pdfium.RenderPage(content, i, dpi)
		if err != nil {
			return nil, fmt.Errorf("Youtu-Parsing-Omni render page %d: %w", i+1, err)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, rendered); err != nil {
			return nil, fmt.Errorf("Youtu-Parsing-Omni encode page %d: %w", i+1, err)
		}
		page, err := recognize(buf.Bytes(), i)
		if err != nil {
			return nil, fmt.Errorf("Youtu-Parsing-Omni page %d: %w", i+1, err)
		}
		page.Index = i
		pages = append(pages, page)
	}
	return pages, nil
}
