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

package pdf

import (
	"context"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// ParseRawViaPageClient is the test-only bridge that keeps in-process parsing
// tests exercising the unified PageParser seam. It mirrors the removed ParseRaw
// signature (engine + DocAnalyzer) but routes through ParseWithPageClient with
// a LocalPageParser, so tests and production share one page pipeline.
// testLocalParser wraps a DocAnalyzer as the LocalPageParser used by the
// unified page pipeline (data-based ParsePageService callers).
func testLocalParser(a pdf.DocAnalyzer) PageParser {
	return NewLocalPageParser(
		NewParser(pdf.DefaultParserConfig()),
		func() (pdf.DocAnalyzer, bool) {
			if a == nil {
				return nil, false
			}
			return a, true
		},
	)
}

func (p *Parser) ParseRawViaPageClient(ctx context.Context, engine pdf.PDFEngine, analyzer pdf.DocAnalyzer) (*pdf.ParseResult, error) {
	lp := NewLocalPageParser(p, func() (pdf.DocAnalyzer, bool) {
		if analyzer == nil {
			return nil, false
		}
		return analyzer, true
	})
	return p.ParseWithPageClient(ctx, engine, lp)
}
