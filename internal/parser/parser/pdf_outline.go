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
	doctype "ragflow/internal/deepdoc/parser/type"
)

// pdfOutlinesFromPDF reads a PDF's bookmark tree. The native engine backs it
// under cgo; without cgo it reports no bookmarks.
var pdfOutlinesFromPDF = pdfOutlinesFromData

// ExtractPDFOutlines reads the PDF's outline bookmark tree. Under cgo, it is
// backed by pdfium; without cgo it returns nil.
func ExtractPDFOutlines(data []byte) []doctype.Outline {
	return pdfOutlinesFromPDF(data)
}

// AttachPDFOutlines populates File["outline"] from the source PDF's bookmarks,
// mutating result.File in place. Remote engines return document content only,
// so their results carry an empty outline and the title chunker, which derives
// heading levels from bookmarks, has nothing to work with. A result that
// already carries an outline keeps it, so the engine that read the bookmarks
// stays authoritative. Both boundaries that hand out a PDF parse result — the
// built-in parse methods and the ingestion dispatch — hold the source bytes and
// call this themselves.
func AttachPDFOutlines(result ParseResult, data []byte) ParseResult {
	if result.Err != nil || result.File == nil {
		return result
	}
	if existing, ok := result.File["outline"].([]map[string]any); ok && len(existing) > 0 {
		return result
	}
	if outlines := pdfOutlinesFromPDF(data); len(outlines) > 0 {
		result.File["outline"] = outlinesToFileMeta(outlines)
	}
	return result
}
