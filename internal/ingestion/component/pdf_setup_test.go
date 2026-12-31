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

func TestResolvePDFDispatchSetupNormalization(t *testing.T) {
	raw := schema.ParserSetup{
		keyParseMethod:      "  MINERU  ",
		keyLayoutRecognizer: "\tModel-X@Default@MinerU\n",
		keyPages:            []any{[]any{1, 2}},
	}
	got := resolvePDFDispatchSetup(raw)
	if got.Method != "  MINERU  " {
		t.Fatalf("Method = %q, want the raw trimmed value", got.Method)
	}
	if got.MethodLower != "mineru" {
		t.Fatalf("MethodLower = %q, want mineru", got.MethodLower)
	}
	if got.LayoutLower != "model-x@default@mineru" {
		t.Fatalf("LayoutLower = %q", got.LayoutLower)
	}
	if got.raw[keyPages] == nil {
		t.Fatal("raw setup was not retained for downstream dispatch")
	}
}

func TestBackendSelectorCandidatePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, method, layout, want string
	}{
		{"layout wins", "mineru", "model-x@default@MinerU", "model-x@default@MinerU"},
		{"blank layout falls back", "mineru", "   ", "mineru"},
		{"empty layout falls back", "custom-vlm", "", "custom-vlm"},
		{"both blank", "", "\t", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBackendSelector(schema.ParserSetup{keyParseMethod: tc.method, keyLayoutRecognizer: tc.layout})
			if got := b.candidate(); got != tc.want {
				t.Fatalf("candidate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBackendSelectorUUIDProbeCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, method, layout string
		want                 bool
	}{
		{"empty", "", "", false},
		{"named parse method", "deepdoc", "", false},
		{"bare model id", "7c1d2e3f4a5b46c7d8e9f0a1b2c3d4e5", "", true},
		{"composite selector", "", "model-x@default@MinerU", true},
		{"uuid marker", "uuid-mineru", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBackendSelector(schema.ParserSetup{keyParseMethod: tc.method, keyLayoutRecognizer: tc.layout})
			if got := b.isUUIDProbeCandidate(); got != tc.want {
				t.Fatalf("isUUIDProbeCandidate = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBackendSelectorModelRef(t *testing.T) {
	for _, tc := range []struct {
		name, method, layout string
		byUUID, uuidOnly     bool
		want                 string
	}{
		{"explicit MonkeyOCR ID", "monkeyocr", "model-b", false, false, "model-b"},
		{"explicit MonkeyOCRv2 layout wins", "read@a@MonkeyOCRv2", " model-b ", false, false, "model-b"},
		{"explicit MonkeyOCR default", "monkeyocr", "MonkeyOCR", false, false, ""},
		{"bare name", "mineru", "", false, false, ""},
		{"composite forwarded", "model-x@default@MinerU", "", false, false, "model-x@default@MinerU"},
		{"uuid forwarded", "uuid-mineru", "", true, false, "uuid-mineru"},
		{"uuid-only keeps composite empty", "", "model-x@default@PaddleOCR", false, true, ""},
		{"uuid-only forwards resolved uuid", "uuid-paddleocr", "", true, true, "uuid-paddleocr"},
		{"blank layout does not hide method composite", "model-x@default@MinerU", "  ", false, false, "model-x@default@MinerU"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBackendSelector(schema.ParserSetup{keyParseMethod: tc.method, keyLayoutRecognizer: tc.layout})
			if got := b.modelRef(tc.byUUID, tc.uuidOnly); got != tc.want {
				t.Fatalf("modelRef = %q, want %q", got, tc.want)
			}
		})
	}
}
