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
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// TestNewParserComponent_NormalizesImageSetup pins the D1 invariant: the image
// setup is normalized at the parser boundary, after legacy "setups" flattening
// and before the defaults are overlaid. A legacy VLM reference must land in
// image_vision_model_id with OCR off — if normalization ran after the default
// merge, the new default's ocr_enabled:true would flip it to local OCR and
// silently discard the model choice.
func TestNewParserComponent_NormalizesImageSetup(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		check  func(t *testing.T, got map[string]any)
	}{
		{
			name: "top-level legacy VLM ref normalizes",
			params: map[string]any{
				"enable_vision_enhancement": true,
				"image":                     map[string]any{"parse_method": "gpt-4o@OpenAI"},
			},
			check: func(t *testing.T, got map[string]any) {
				assertImageContract(t, got, false, "deepdoc", "", "gpt-4o@OpenAI")
			},
		},
		{
			name: "nested legacy setups shape normalizes too",
			params: map[string]any{
				"enable_vision_enhancement": true,
				"setups": map[string]any{
					"image": map[string]any{"parse_method": "gpt-4o@OpenAI"},
				},
			},
			check: func(t *testing.T, got map[string]any) {
				assertImageContract(t, got, false, "deepdoc", "", "gpt-4o@OpenAI")
			},
		},
		{
			name:   "legacy ocr token normalizes with OCR on",
			params: map[string]any{"image": map[string]any{"parse_method": "ocr"}},
			check: func(t *testing.T, got map[string]any) {
				assertImageContract(t, got, true, "deepdoc", "", "")
			},
		},
		{
			name: "legacy ocr_model_id selects paddleocr",
			params: map[string]any{
				"image": map[string]any{"ocr_model_id": "model-b"},
			},
			check: func(t *testing.T, got map[string]any) {
				assertImageContract(t, got, true, "paddleocr", "model-b", "")
			},
		},
		{
			name: "new contract fields pass through",
			params: map[string]any{
				"image": map[string]any{
					"ocr_enabled": true, "parse_method": "paddleocr",
					"layout_recognizer": "model-b", "image_vision_model_id": "",
				},
			},
			check: func(t *testing.T, got map[string]any) {
				assertImageContract(t, got, true, "paddleocr", "model-b", "")
			},
		},
		{ // Adversarial: a switch-present config with a stale VLM ref in
			// parse_method must be a compile error, not silently rerouted.
			name: "stale VLM ref with switch present is rejected",
			params: map[string]any{
				"image": map[string]any{
					"ocr_enabled": true, "parse_method": "gpt-4o@OpenAI",
				},
			},
			check: func(t *testing.T, got map[string]any) {
				t.Error("expected NewParserComponent to reject a stale VLM ref")
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			component, err := NewParserComponent(c.params)
			if c.name == "stale VLM ref with switch present is rejected" {
				if err == nil {
					t.Fatal("NewParserComponent() error = nil, want rejection")
				}
				return
			}
			if err != nil {
				t.Fatalf("NewParserComponent(): %v", err)
			}
			pc, ok := component.(*ParserComponent)
			if !ok {
				t.Fatalf("component has type %T, want *ParserComponent", component)
			}
			c.check(t, pc.setups["image"])
		})
	}
}

func assertImageContract(t *testing.T, setup map[string]any, wantOCR bool, wantEngine, wantLayout, wantVLM string) {
	t.Helper()
	if got, ok := setup["ocr_enabled"].(bool); !ok || got != wantOCR {
		t.Errorf("ocr_enabled = %v (%T), want %v", setup["ocr_enabled"], setup["ocr_enabled"], wantOCR)
	}
	for key, want := range map[string]string{
		"parse_method":          wantEngine,
		"layout_recognizer":     wantLayout,
		"image_vision_model_id": wantVLM,
	} {
		if got, ok := setup[key].(string); !ok || got != want {
			t.Errorf("%s = %v (%T), want %q", key, setup[key], setup[key], want)
		}
	}
	for _, retired := range []string{"ocr_model_id", "deepdoc_instance_id"} {
		if _, exists := setup[retired]; exists {
			t.Errorf("retired key %q must not survive normalization: %#v", retired, setup)
		}
	}
}

// TestParserNormalization_DoesNotTouchPDF is adversarial: the shared
// parse_method key on the PDF family must keep its own contract (deepdoc /
// mineru model selectors), never the image normalization rules.
func TestParserNormalization_DoesNotTouchPDF(t *testing.T) {
	component, err := NewParserComponent(map[string]any{
		"pdf":   map[string]any{"parse_method": "mineru"},
		"image": map[string]any{"parse_method": "ocr"},
	})
	if err != nil {
		t.Fatalf("NewParserComponent(): %v", err)
	}
	pc := component.(*ParserComponent)
	if got := pc.setups["pdf"]["parse_method"]; got != "mineru" {
		t.Errorf("pdf parse_method = %v, want mineru (image normalization leaked)", got)
	}
}

// TestMigratedImageSetup_EndToEnd is the migration-then-parse regression guard:
// a config already in the unified shape (what v000005 writes) must reach the
// DeepDoc resolver with layout_recognizer as the instance reference, and keep
// no retired keys. This catches shape/type breakage between migration and the
// parser boundary that a pure normalizer test cannot see.
func TestMigratedImageSetup_EndToEnd(t *testing.T) {
	withFileComponentTestDB(t)

	prev := resolveImageDeepDocAnalyzerHook
	t.Cleanup(func() { resolveImageDeepDocAnalyzerHook = prev })
	var gotRef string
	resolveImageDeepDocAnalyzerHook = func(_ context.Context, _ *gorm.DB, _ string, ref string) (deepdoctype.DocAnalyzer, error) {
		gotRef = ref
		return &pictureTableAnalyzer{}, nil
	}

	component, err := NewParserComponent(map[string]any{
		"image": map[string]any{
			"ocr_enabled": true, "parse_method": "deepdoc",
			"layout_recognizer": "migrated-instance", "image_vision_model_id": "",
		},
	})
	if err != nil {
		t.Fatalf("NewParserComponent(): %v", err)
	}
	_, err = component.(*ParserComponent).Invoke(t.Context(), dao.DB, map[string]any{
		"binary": picturePNG(t), "name": "migrated.png", "file_type": "png", "tenant_id": "t1",
	})
	if err != nil {
		t.Fatalf("Invoke(): %v", err)
	}
	if gotRef != "migrated-instance" {
		t.Errorf("DeepDoc resolver got %q, want layout_recognizer %q", gotRef, "migrated-instance")
	}
}

// TestPollutedCanvas_DoesNotFabricatePerImageVLM pins the D3 capability
// boundary: a canvas already rewritten by the old frontend (image has only
// ocr_enabled:false and no parse_method; the VLM ref was hoisted to the global
// model) must load without error, keep the global model, and leave
// image_vision_model_id empty. The migration cannot recover lost data.
func TestPollutedCanvas_DoesNotFabricatePerImageVLM(t *testing.T) {
	component, err := NewParserComponent(map[string]any{
		"enable_vision_enhancement": true,
		"vlm":                       map[string]any{"llm_id": "hoisted-vlm@Provider"},
		"image":                     map[string]any{"ocr_enabled": false},
	})
	if err != nil {
		t.Fatalf("NewParserComponent(): %v", err)
	}
	pc := component.(*ParserComponent)
	assertImageContract(t, pc.setups["image"], false, "deepdoc", "", "")
	if pc.vision.modelID != "hoisted-vlm@Provider" {
		t.Errorf("global vision model = %q, want the preserved hoisted value", pc.vision.modelID)
	}
}
