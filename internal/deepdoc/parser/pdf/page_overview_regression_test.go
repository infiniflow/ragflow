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
	"strings"
	"testing"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// T3: an oversized-page overview that reports an explicit Err with no boxes
// must not erase the boxes already collected from tiles.
func TestParseOversizedViaParserOverviewErrKeepsTiles(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	fp := &regressionPageParser{
		parseFunc: func(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
			for _, f := range in.Features {
				if f == doctype.PageFeatureOCR {
					return doctype.PageParseResult{
						PageNumber: in.PageNumber,
						Boxes:      []doctype.TextBox{{Text: "tile-text", X0: 1, X1: 20, Top: 1, Bottom: 8, PageNumber: in.PageNumber}},
					}, nil
				}
			}
			return doctype.PageParseResult{PageNumber: in.PageNumber, Err: "explicit failure", Boxes: nil}, nil
		},
	}
	r := NewParser(doctype.DefaultParserConfig()).parseOversizedViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp, 10148.39, 2000)
	if r.Err != "" {
		t.Fatalf("overview Err must degrade to a warning, got Err=%q", r.Err)
	}
	if len(r.Boxes) == 0 {
		t.Fatal("overview explicit failure erased boxes collected from tiles")
	}
	if !strings.Contains(strings.Join(r.Warnings, " | "), "overview: explicit failure") {
		t.Errorf("warnings = %v, want overview explicit failure", r.Warnings)
	}
}
