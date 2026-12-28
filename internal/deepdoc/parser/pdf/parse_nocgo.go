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

//go:build !cgo

package pdf

import (
	"fmt"

	pdf "ragflow/internal/deepdoc/parser/type"
)

// NewEngine is the no-CGO stub. Production paths map the "cgo required" error
// to ErrPDFEngineUnavailable via the string check in pdf_parser_common.go.
func NewEngine(pdfBytes []byte) (pdf.PDFEngine, error) {
	return nil, fmt.Errorf("deepdoc/pdf: cgo required")
}
