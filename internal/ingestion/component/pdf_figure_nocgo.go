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

package component

import (
	"context"
	"errors"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

type pdfFigureCropper struct{}

func (*pdfFigureCropper) close() {}
func (*pdfFigureCropper) crop(context.Context, []byte, []deepdoctype.Position) ([]byte, error) {
	return nil, errors.New("PDF rendering requires cgo")
}
func pdfSourcePositions(map[string]any) ([]deepdoctype.Position, bool) { return nil, false }
