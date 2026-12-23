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
	"context"
	"image"
	"testing"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// TestParseViaPageServiceDedups pins that the production image path runs the
// full layout assembly (dedup), not just 3 steps. Two identical boxes must
// collapse into one text block.
func TestParseViaPageServiceDedups(t *testing.T) {
	fp := &fakeImagePageParser{res: doctype.PageParseResult{
		PageNumber: 0, PageHeight: 100, PageWidth: 100,
		Boxes: []doctype.TextBox{
			{Text: "same text", X0: 1, X1: 20, Top: 1, Bottom: 8, PageNumber: 0, HasPageNumber: true},
			{Text: "same text", X0: 1, X1: 20, Top: 1, Bottom: 8, PageNumber: 0, HasPageNumber: true},
		},
	}}
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	blocks, err := ParseViaPageService(context.Background(), img, fp)
	if err != nil {
		t.Fatalf("ParseViaPageService: %v", err)
	}
	if len(blocks) != 1 {
		t.Errorf("blocks = %d, want 1 after dedup; blocks=%+v", len(blocks), blocks)
	}
}
