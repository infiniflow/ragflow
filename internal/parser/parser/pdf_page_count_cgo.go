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

package parser

import (
	"context"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
)

// pdfiumPageCount returns the number of pages PDFium reads from the PDF, or 0
// when PDFium cannot open it. PDFium opens every standard security handler,
// AES-256 included, when the user password is empty.
func pdfiumPageCount(ctx context.Context, data []byte) int {
	_, count, err := pdfium.PageSizes(ctx, data, nil)
	if err != nil {
		return 0
	}
	return count
}
