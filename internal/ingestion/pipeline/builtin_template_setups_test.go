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

// TestBuiltinTemplateParserSetupsReachComponents pins that every option a
// built-in template declares on a Parser node's canvas setup is also present
// in that node's component params. The canvas form is what the template shows;
// the component params are what the pipeline executes. An option that exists
// only on the canvas side never takes effect.
func TestBuiltinTemplateParserSetupsReachComponents(t *testing.T) {
	type dslShape struct {
		Components map[string]struct {
			Obj struct {
				Params map[string]any `json:"params"`
			} `json:"obj"`
		} `json:"components"`
		Graph struct {
			Nodes []struct {
				ID   string `json:"id"`
				Data struct {
					Form struct {
						Setups []map[string]any `json:"setups"`
					} `json:"form"`
				} `json:"data"`
			} `json:"nodes"`
		} `json:"graph"`
	}

	registry, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("DefaultRegistry: %v", err)
	}
	refs := registry.Refs()
	if len(refs) == 0 {
		t.Fatal("registry returned no built-in templates")
	}
	for _, ref := range refs {
		raw, err := LoadBuiltinDSL(ref)
		if err != nil {
			t.Fatalf("LoadBuiltinDSL(%q): %v", ref, err)
		}
		var dsl dslShape
		if err := json.Unmarshal([]byte(raw), &dsl); err != nil {
			t.Fatalf("unmarshal %q: %v", ref, err)
		}
		for _, node := range dsl.Graph.Nodes {
			if len(node.Data.Form.Setups) == 0 {
				continue
			}
			component, ok := dsl.Components[node.ID]
			if !ok {
				t.Errorf("%s: canvas node %q has setups but no component", ref, node.ID)
				continue
			}
			for _, setup := range node.Data.Form.Setups {
				family, _ := setup["fileFormat"].(string)
				if family == "" {
					continue
				}
				params, _ := component.Obj.Params[family].(map[string]any)
				for key, want := range setup {
					if key == "fileFormat" {
						continue
					}
					got, present := params[key]
					if !present {
						t.Errorf("%s: %s.%s.%s=%v is declared on the canvas but missing from the component params", ref, node.ID, family, key, want)
						continue
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("%s: %s.%s.%s is %v on the canvas but %v in the component params", ref, node.ID, family, key, want, got)
					}
				}
			}
		}
	}
}
