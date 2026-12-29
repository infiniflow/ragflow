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

	"ragflow/internal/utility"
)

// PDFPageCount returns the number of pages in a PDF document, or 0 when the
// bytes cannot be read as a PDF. It prefers PDFium when the build has cgo and
// falls back to the pure-Go reader otherwise.
func PDFPageCount(ctx context.Context, data []byte) int {
	if len(data) == 0 || ctx.Err() != nil {
		return 0
	}
	pages := pdfiumPageCount(ctx, data)
	if ctx.Err() != nil || pages > utility.MaxPDFPages {
		return 0
	}
	if pages > 0 {
		return pages
	}
	pages = doclingReaderPageCount(data)
	if ctx.Err() != nil {
		return 0
	}
	return pages
}
