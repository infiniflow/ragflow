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
	"testing"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// TestAssemblePageSections_MergesNonOCRBoxes pins that the single-page assembly wrapper
// runs the full buildLayout chain, so boxes merge into one section — the regression
// the image path hit when it only did ExtractTableAndReplace+BoxesToSections+MergeCaptions.
// Non-OCR boxes bypass the dedup passes and are merged by NaiveVerticalMerge instead.
// Assert the observable merged text rather than claiming deduplication.
func TestAssemblePageSections_MergesNonOCRBoxes(t *testing.T) {
	boxes := []doctype.TextBox{
		{Text: "same text", X0: 1, X1: 20, Top: 1, Bottom: 8, PageNumber: 0, HasPageNumber: true},
		{Text: "same text", X0: 1, X1: 20, Top: 1, Bottom: 8, PageNumber: 0, HasPageNumber: true},
	}
	sections, _ := AssemblePageSections(
		context.Background(), boxes, nil, 100,
		0, 0, false, doctype.DefaultParserConfig(),
	)
	// The two identical non-OCR boxes merge into one section carrying both texts.
	if len(sections) != 1 {
		t.Errorf("sections = %d, want 1 merged section; sections=%+v", len(sections), sections)
	} else if sections[0].Text != "same text same text" {
		t.Errorf("section text = %q, want merged \"same text same text\"", sections[0].Text)
	}
}

// TestAssemblePageSectionsPropagatesCancel pins that a cancelled context is
// surfaced, not silently swallowed (buildLayout returns ctx.Err()).
func TestAssemblePageSectionsPropagatesCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := AssemblePageSections(ctx, nil, nil, 100,
		0, 0, false, doctype.DefaultParserConfig())
	if err == nil {
		t.Fatal("AssemblePageSections swallowed cancelled context; want error")
	}
}
