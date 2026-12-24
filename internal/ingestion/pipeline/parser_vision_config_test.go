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

package pipeline

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestBuildParserConfigPreservesGlobalVisionSettings(t *testing.T) {
	const id = "Parser:HipSignsRhyme"
	for _, enabled := range []bool{true, false} {
		for _, model := range []string{"model-B", ""} {
			want := map[string]any{"enable_vision_enhancement": enabled, "vlm": map[string]any{"llm_id": model}}
			params := buildTestParserConfig(t, generalDSL(t), map[string]any{id: want})[id].(map[string]any)
			for key, value := range want {
				if !reflect.DeepEqual(params[key], value) {
					t.Fatalf("existing canvas saved %s = %v, want %v", key, params[key], value)
				}
			}
		}
	}
}

// builtinVisionEnhancementDefaults lets edition tests register builtin
// templates that opt into vision enhancement by default. Community templates
// keep the zero value (off), and the model id stays empty so the runtime
// resolves the tenant's default image2text model.
var builtinVisionEnhancementDefaults = map[string]bool{}

func TestBuiltinParserVisionSettings(t *testing.T) {
	registry, err := DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if len(registry.Refs()) == 0 {
		t.Fatal("no builtin templates")
	}
	for _, ref := range registry.Refs() {
		t.Run(ref, func(t *testing.T) {
			wantVision := builtinVisionEnhancementDefaults[ref]
			template, ok := registry.Get(ref)
			if !ok {
				t.Fatal("missing builtin template")
			}
			dsl, err := json.Marshal(template.DSL)
			if err != nil {
				t.Fatal(err)
			}
			id := ExtractParserCpnID(dsl, "Parser")
			if id == "" {
				// Memory pipelines run on memory messages, not parsed documents, so
				// they have no Parser node and no vision settings to pin.
				t.Skip("template has no Parser")
			}
			defaults, err := ComponentParamsDefaults(dsl)
			if err != nil {
				t.Fatal(err)
			}
			checkDefaults := func(params map[string]any) {
				t.Helper()
				if params["enable_vision_enhancement"] != wantVision || !reflect.DeepEqual(params["vlm"], map[string]any{"llm_id": ""}) {
					t.Errorf("default vision settings = %v / %v, want enable=%v with an empty model", params["enable_vision_enhancement"], params["vlm"], wantVision)
				}
			}
			checkDefaults(defaults[id])
			parserForms := 0
			graph := template.DSL["graph"].(map[string]any)
			for _, raw := range graph["nodes"].([]any) {
				data := raw.(map[string]any)["data"].(map[string]any)
				if data["label"] == "Parser" {
					checkDefaults(data["form"].(map[string]any))
					parserForms++
				}
			}
			if parserForms == 0 {
				t.Fatal("missing Parser graph form")
			}
			for _, enabled := range []bool{true, false} {
				want := map[string]any{"enable_vision_enhancement": enabled, "vlm": map[string]any{"llm_id": "model-B"}}
				params := buildTestParserConfig(t, dsl, map[string]any{id: want})[id].(map[string]any)
				for key, value := range want {
					if !reflect.DeepEqual(params[key], value) {
						t.Fatalf("saved %s = %v, want %v", key, params[key], value)
					}
				}
			}
		})
	}
}
