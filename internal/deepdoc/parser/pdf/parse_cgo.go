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

package pdf

import (
	"context"
	"fmt"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// Parse runs the full PDF extraction pipeline from raw bytes.
//
// Engine lifetime / ownership: Parse creates the native PDF engine and
// transfers ownership of it to the returned *pdf.ParseResult (result.Engine is
// populated inside ParseRaw/processPages). Parse must therefore NOT close the
// engine itself.
//
// The caller (the adapter layer: pdfParseResultToJSONWithOptions) releases the
// engine via result.Close() once serialization is complete. The only place Parse
// closes the engine is on its own error return, since in that case no
// ParseResult is handed back for the caller to release.
func (p *Parser) Parse(ctx context.Context, data []byte, docAnalyzer pdf.DocAnalyzer) (*pdf.ParseResult, error) {
	engine, err := NewEngine(data)
	if err != nil {
		return nil, fmt.Errorf("pdfoxide.NewEngine: %w", err)
	}
	res, err := p.ParseRaw(ctx, engine, docAnalyzer)
	if err != nil {
		_ = engine.Close()
		return nil, err
	}
	return res, nil
}
