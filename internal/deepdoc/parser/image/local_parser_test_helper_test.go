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

package imageparser

import (
	"errors"
	"image"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// localPageParser wraps a DocAnalyzer as the LocalPageParser used by the
// unified page pipeline, so image parsing tests exercise the same PageParser
// seam as production (formerly via imageparser.Parse).
func localPageParser(a doctype.DocAnalyzer) deepdocpdf.PageParser {
	return deepdocpdf.NewLocalPageParser(
		deepdocpdf.NewParser(doctype.DefaultParserConfig()),
		func() (doctype.DocAnalyzer, bool) {
			if a == nil {
				return nil, false
			}
			return a, true
		},
	)
}

// testPageEngine adapts a decoded image to PDFEngine for tests that exercise
// the document-level assembleDocument path (figure consolidation), matching
// the removed production pageEngine but scoped to tests only.
type testPageEngine struct {
	img image.Image
}

func (e *testPageEngine) PageCount() (int, error)                      { return 1, nil }
func (e *testPageEngine) ExtractChars(int) ([]doctype.TextChar, error) { return nil, nil }
func (e *testPageEngine) RenderPage(int, float64) ([]byte, error) {
	return nil, errors.New("no PDF bytes")
}
func (e *testPageEngine) RenderPageImage(pg int, _ float64) (image.Image, error) {
	if pg != 0 || e.img == nil {
		return nil, errors.New("no page")
	}
	return e.img, nil
}
func (e *testPageEngine) RawData() []byte                      { return nil }
func (e *testPageEngine) Outlines() ([]doctype.Outline, error) { return nil, nil }
func (e *testPageEngine) Close() error                         { return nil }
