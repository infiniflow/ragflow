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

package common

import (
	"reflect"
	"strings"
	"testing"
)

// TestNormalizeImageSetup pins the single canonical mapping from every legacy
// and current image parser setup shape onto one contract. Each case is written
// against the design truth table; adversarial cases make each rule falsifiable
// (a wrong implementation would emit a different map or fail to error).
func TestNormalizeImageSetup(t *testing.T) {
	cases := []struct {
		name    string
		in      map[string]any
		want    map[string]any
		wantErr string
	}{
		// --- legacy OCR shapes (no ocr_enabled switch) ---
		{
			name: "legacy empty instance",
			in:   map[string]any{"ocr_model_id": "", "deepdoc_instance_id": "inst-42"},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "inst-42", "image_vision_model_id": "",
			},
		},
		{
			name: "legacy no instance",
			in:   map[string]any{"ocr_model_id": ""},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "",
			},
		},
		{ // ocr_model_id names a PaddleOCR model; wins over the legacy deepdoc instance.
			name: "legacy paddleocr model",
			in:   map[string]any{"ocr_model_id": "model-b", "deepdoc_instance_id": "inst-42"},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "model-b", "image_vision_model_id": "",
			},
		},
		{
			name: "legacy parse_method ocr",
			in:   map[string]any{"parse_method": "ocr"},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "",
			},
		},
		{
			name: "legacy parse_method empty",
			in:   map[string]any{"parse_method": ""},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "",
			},
		},
		{ // EqualFold must treat the uppercase token as OCR, not a VLM ref.
			name: "legacy parse_method OCR uppercase",
			in:   map[string]any{"parse_method": " OCR "},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "",
			},
		},
		{ // The load-bearing legacy case: a VLM ref moves into the per-image field.
			name: "legacy VLM ref",
			in:   map[string]any{"parse_method": "gpt-4o@OpenAI"},
			want: map[string]any{
				"ocr_enabled": false, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "gpt-4o@OpenAI",
			},
		},
		{ // Engine-token literal without new fields was a VLM ref under the old reader.
			name: "legacy engine token without new fields is a VLM ref",
			in:   map[string]any{"parse_method": "deepdoc"},
			want: map[string]any{
				"ocr_enabled": false, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "deepdoc",
			},
		},
		{
			name: "explicit per-image VLM wins over legacy ref",
			in:   map[string]any{"parse_method": "legacy-ref", "image_vision_model_id": "explicit"},
			want: map[string]any{
				"ocr_enabled": false, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "explicit",
			},
		},

		// --- new contract: already-normalized configs pass through unchanged ---
		{
			name: "new deepdoc pass through",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "inst-1", "image_vision_model_id": "",
			},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "inst-1", "image_vision_model_id": "",
			},
		},
		{
			name: "new paddleocr pass through",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "model-b", "image_vision_model_id": "",
			},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "model-b", "image_vision_model_id": "",
			},
		},
		{ // Legacy ocr_model_id still selects paddleocr (the old reader did so);
			// a non-empty new layout is kept as that engine's model ref.
			name: "legacy ocr_model_id selects paddleocr beside a new layout",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "",
				"layout_recognizer": "new-model", "ocr_model_id": "old-model",
			},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "new-model", "image_vision_model_id": "",
			},
		},
		{ // Unrelated keys must survive a load/save round-trip.
			name: "unrelated keys preserved",
			in: map[string]any{
				"ocr_enabled": true, "system_prompt": "keep me", "lang": "fr",
			},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "",
				"system_prompt": "keep me", "lang": "fr",
			},
		},
		{ // Whitespace-only values normalize to empty, never sent as a model ref.
			name: "whitespace strings trim to empty",
			in: map[string]any{
				"parse_method": "  ", "deepdoc_instance_id": "   ",
				"image_vision_model_id": "   ",
			},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "",
			},
		},
		{ // With the switch present, a PADDLEOCR token plus a legacy model ID
			// normalizes to the paddleocr engine after trimming both values.
			name: "trim around valid values",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "  PADDLEOCR  ",
				"ocr_model_id": "  model-b  ",
			},
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "model-b", "image_vision_model_id": "",
			},
		},

		// --- error paths: adversarial fixtures that a reader would swallow ---
		{
			name: "switch present with non-engine parse_method is an error",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "gpt-4o@OpenAI",
			},
			wantErr: "parse_method",
		},
		{
			name: "engine token without switch but with new field is an error",
			in: map[string]any{
				"parse_method": "deepdoc", "layout_recognizer": "inst-1",
			},
			wantErr: "ocr_enabled",
		},
		{
			name: "deepdoc engine conflicting with ocr_model_id is an error",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"ocr_model_id": "model-b",
			},
			wantErr: "ocr_model_id",
		},
		{ // D2: an explicit paddleocr engine with no model is a configuration
			// error regardless of the OCR switch — never a silent fallback.
			name: "paddleocr engine without a model is an error",
			in: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "",
			},
			wantErr: "layout_recognizer",
		},
		{
			name: "paddleocr engine without a model and OCR off is still an error",
			in: map[string]any{
				"ocr_enabled": false, "parse_method": "paddleocr",
				"layout_recognizer": "", "image_vision_model_id": "vlm@Provider",
			},
			wantErr: "layout_recognizer",
		},
		{name: "non-bool ocr_enabled", in: map[string]any{"ocr_enabled": "true"}, wantErr: "ocr_enabled"},
		{name: "non-string parse_method", in: map[string]any{"parse_method": 42}, wantErr: "parse_method"},
		{name: "non-string ocr_model_id", in: map[string]any{"ocr_model_id": 42}, wantErr: "ocr_model_id"},
		{name: "non-string deepdoc_instance_id", in: map[string]any{"deepdoc_instance_id": 42}, wantErr: "deepdoc_instance_id"},
		{name: "non-string layout_recognizer", in: map[string]any{"layout_recognizer": 42}, wantErr: "layout_recognizer"},
		{name: "non-string image_vision_model_id", in: map[string]any{"image_vision_model_id": 42}, wantErr: "image_vision_model_id"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := cloneImageSetup(c.in)
			got, err := NormalizeImageSetup(c.in)
			if c.wantErr != "" {
				if err == nil {
					t.Fatalf("NormalizeImageSetup() error = nil, want error containing %q; got %v", c.wantErr, got)
				}
				if !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("NormalizeImageSetup() error = %q, want it to mention %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeImageSetup(): %v", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("NormalizeImageSetup() = %#v, want %#v", got, c.want)
			}
			if !reflect.DeepEqual(c.in, before) {
				t.Errorf("NormalizeImageSetup() mutated its input: got %#v, want %#v", c.in, before)
			}
			// Idempotency: normalizing the output again must be a no-op.
			twice, err := NormalizeImageSetup(got)
			if err != nil {
				t.Fatalf("second NormalizeImageSetup(): %v", err)
			}
			if !reflect.DeepEqual(twice, got) {
				t.Errorf("NormalizeImageSetup() not idempotent: once=%#v twice=%#v", got, twice)
			}
		})
	}
}

func cloneImageSetup(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
