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

type fakeImagePageParser struct {
	gotReq doctype.PageInput
	res    doctype.PageParseResult
}

func (f *fakeImagePageParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	f.gotReq = in
	return f.res, nil
}

// TestParseViaPageService is the RED test for image page-service parsing: an
// image must be sent as a single /parse/page request (DLA-scale zoom, empty text
// layer) and the returned boxes/tables converted into reading-order blocks. The
// zoom must be DlaScale, not 1, so the service returns PDF-point-space boxes
// that cropSection can map back to pixels.
func TestParseViaPageService(t *testing.T) {
	fp := &fakeImagePageParser{res: doctype.PageParseResult{
		PageNumber: 0, PageHeight: 100, PageWidth: 100,
		Boxes: []doctype.TextBox{{Text: "Hello world", Top: 10, Bottom: 20, X0: 5, X1: 90}},
	}}
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))

	blocks, err := ParseViaPageService(context.Background(), img, fp)
	if err != nil {
		t.Fatalf("ParseViaPageService: %v", err)
	}
	if fp.gotReq.PageNumber != 0 || fp.gotReq.Zoom != doctype.DlaScale || fp.gotReq.Image == nil {
		t.Fatalf("unexpected input: page=%d zoom=%v image_nil=%v", fp.gotReq.PageNumber, fp.gotReq.Zoom, fp.gotReq.Image == nil)
	}
	if len(fp.gotReq.TextLayer) != 0 {
		t.Fatalf("text layer should be empty for an image, got %d", len(fp.gotReq.TextLayer))
	}
	if len(blocks) != 1 || blocks[0].Kind != BlockText || blocks[0].Text != "Hello world" {
		t.Fatalf("blocks = %+v, want one text block 'Hello world'", blocks)
	}
}
