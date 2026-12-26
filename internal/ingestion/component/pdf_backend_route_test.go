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
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

func TestSelectDedicatedBackendSelections(t *testing.T) {
	for _, tc := range []struct {
		name, field, value, wantBackend, wantRef string
	}{
		{"mineru bare", keyParseMethod, "mineru", "mineru", ""},
		{"mineru composite", keyParseMethod, "model-x@default@MinerU", "mineru", "model-x@default@MinerU"},
		{"mineru uuid", keyLayoutRecognizer, "uuid-mineru", "mineru", "uuid-mineru"},
		{"unlimited bare", keyParseMethod, "unlimited-ocr-2", "unlimited-ocr-2", ""},
		{"unlimited composite", keyLayoutRecognizer, "model-x@default@Unlimited-OCR-2", "unlimited-ocr-2", "model-x@default@Unlimited-OCR-2"},
		{"monkeyocr bare", keyParseMethod, "monkeyocr", "monkeyocr", ""},
		{"monkeyocrv2 bare", keyParseMethod, "monkeyocrv2", "monkeyocrv2", ""},
		{"paddle composite no ref", keyLayoutRecognizer, "model-x@default@PaddleOCR", "paddleocr", ""},
		{"paddle uuid", keyParseMethod, "uuid-paddleocr", "paddleocr", "uuid-paddleocr"},
		{"somark bare", keyParseMethod, "somark", "somark", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &goldenRouteCapture{}
			installGoldenSeams(t, cap, allUUIDs(), nil)
			sel := selectDedicatedBackend(t.Context(), nil, "tenant", schema.ParserSetup{tc.field: tc.value})
			if sel == nil {
				t.Fatal("no dedicated backend selected")
			}
			if sel.backend.name != tc.wantBackend {
				t.Fatalf("backend = %q, want %q", sel.backend.name, tc.wantBackend)
			}
			if sel.modelRef != tc.wantRef {
				t.Fatalf("modelRef = %q, want %q", sel.modelRef, tc.wantRef)
			}
		})
	}
}

func TestSelectDedicatedBackendNoMatchAndTenantPolicy(t *testing.T) {
	t.Run("no match", func(t *testing.T) {
		cap := &goldenRouteCapture{}
		installGoldenSeams(t, cap, allUUIDs(), nil)
		sel := selectDedicatedBackend(t.Context(), nil, "tenant", schema.ParserSetup{keyParseMethod: "deepdoc"})
		if sel != nil {
			t.Fatalf("unexpected selection %q", sel.backend.name)
		}
	})
	t.Run("mineru selected even without tenant", func(t *testing.T) {
		cap := &goldenRouteCapture{}
		installGoldenSeams(t, cap, allUUIDs(), nil)
		sel := selectDedicatedBackend(t.Context(), nil, "", schema.ParserSetup{keyParseMethod: "mineru"})
		if sel == nil || sel.backend.name != "mineru" {
			t.Fatalf("MinerU selection with empty tenant = %v", sel)
		}
	})
	t.Run("somark skipped without tenant", func(t *testing.T) {
		cap := &goldenRouteCapture{}
		installGoldenSeams(t, cap, allUUIDs(), nil)
		sel := selectDedicatedBackend(t.Context(), nil, "", schema.ParserSetup{keyParseMethod: "somark"})
		if sel != nil {
			t.Fatalf("SoMark must be skipped without tenant, got %q", sel.backend.name)
		}
	})
}

func TestResolveVisionBackendKinds(t *testing.T) {
	for _, tc := range []struct {
		name, method, tenant, provider string
		want                           visionKind
		wantModel                      string
	}{
		{"engine-only", "deepdoc", "tenant", "", visionNone, ""},
		{"selected ocr", "custom-ocr", "tenant", "Nace", visionSelectedOCR, "custom-ocr"},
		{"xiaomi sentinel", "xiaomi", "tenant", "XiaomiOCR", visionExplicitOCRBypass, "xiaomi"},
		{"generic vlm", "custom-vlm", "tenant", "", visionGeneric, "custom-vlm"},
		{"generic vlm empty tenant", "custom-vlm", "", "", visionGeneric, "custom-vlm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &goldenRouteCapture{}
			ocr := map[string]string{}
			if tc.provider != "" {
				ocr[tc.method] = tc.provider
			}
			installGoldenSeams(t, cap, allUUIDs(), ocr)
			sel := resolveVisionBackend(t.Context(), nil, tc.tenant, schema.ParserSetup{keyParseMethod: tc.method})
			if sel == nil {
				if tc.want != visionNone {
					t.Fatalf("kind = none, want %v", tc.want)
				}
				return
			}
			if sel.kind != tc.want {
				t.Fatalf("kind = %v, want %v", sel.kind, tc.want)
			}
			if sel.modelID != tc.wantModel {
				t.Fatalf("modelID = %q, want %q", sel.modelID, tc.wantModel)
			}
			if sel.kind == visionSelectedOCR && sel.provider != tc.provider {
				t.Fatalf("provider = %q, want %q", sel.provider, tc.provider)
			}
		})
	}
}
