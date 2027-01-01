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

// pageInputRecorder implements the NEW PageParser signature (ParsePage(ctx,
// PageInput)) and records what the image path hands to the parser.
type pageInputRecorder struct {
	inputs []doctype.PageInput
}

func (r *pageInputRecorder) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	r.inputs = append(r.inputs, in)
	return doctype.PageParseResult{
		PageNumber: in.PageNumber, PageHeight: 100, PageWidth: 100,
		Boxes: []doctype.TextBox{{Text: "Hello world", Top: 10, Bottom: 20, X0: 5, X1: 90}},
	}, nil
}

// TestParseViaPageServicePassesImageDirectly guards the image path under the
// new signature: ParseViaPageService must hand the original image.Image into
// PageInput with zoom=DlaScale (commit ed118e58e contract), no base64 encode.
// The fake only satisfies the new signature, so it cannot compile before the
// interface is migrated.
func TestParseViaPageServicePassesImageDirectly(t *testing.T) {
	rec := &pageInputRecorder{}
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))

	blocks, err := ParseViaPageService(t.Context(), img, rec)
	if err != nil {
		t.Fatalf("ParseViaPageService: %v", err)
	}
	if len(rec.inputs) != 1 {
		t.Fatalf("page parser called %d times, want 1", len(rec.inputs))
	}
	in := rec.inputs[0]
	if in.Image != img {
		t.Fatal("image path did not pass the original image.Image into PageInput")
	}
	if in.Zoom != doctype.DlaScale {
		t.Fatalf("image Zoom = %v, want %v (zoom contract)", in.Zoom, doctype.DlaScale)
	}
	if len(in.TextLayer) != 0 {
		t.Fatalf("image TextLayer = %v, want empty", in.TextLayer)
	}
	if len(blocks) != 1 || blocks[0].Text != "Hello world" {
		t.Fatalf("blocks = %+v", blocks)
	}
}
