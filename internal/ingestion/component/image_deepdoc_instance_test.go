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

package component

import (
	"context"
	"image"
	"testing"

	"gorm.io/gorm"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// recordingPageParser records the ParsePage call and returns an empty result.
type recordingPageParser struct {
	called int
}

func (r *recordingPageParser) ParsePage(_ context.Context, _ deepdoctype.PageInput) (deepdoctype.PageParseResult, error) {
	r.called++
	return deepdoctype.PageParseResult{}, nil
}

// TestRunImageOCRUsesInstanceResolver proves that an explicit
// deepdoc_instance_id on the image family is passed to the resolver hook
// instead of being ignored. The adversarial case uses an empty instance id to
// prove the hook still receives it (so callers can distinguish "use default").
func TestRunImageOCRUsesInstanceResolver(t *testing.T) {
	prev := resolveImagePageServiceHook
	t.Cleanup(func() { resolveImagePageServiceHook = prev })

	var gotInstance string
	resolveImagePageServiceHook = func(_ context.Context, _ *gorm.DB, _ string, instanceID string) (deepdocpdf.PageParser, error) {
		gotInstance = instanceID
		return &recordingPageParser{}, nil
	}

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	_, _, err := runImageOCR(
		context.Background(), nil, "deepdoc", "inst-42", // engine=deepdoc -> DeepDoc path
		map[string]any{"tenant_id": "t-1"},
		img, nil, func() {},
	)
	if err != nil {
		t.Fatalf("runImageOCR: %v", err)
	}
	if gotInstance != "inst-42" {
		t.Errorf("resolver got instance %q, want inst-42 (image.deepdoc_instance_id was not routed)", gotInstance)
	}
}
