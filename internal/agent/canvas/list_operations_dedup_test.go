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

package canvas

import (
	"encoding/json"
	"reflect"
	"testing"

	_ "ragflow/internal/agent/component"
)

func TestListOperationsDedupPreservesJSONShapes(t *testing.T) {
	dsl := &Canvas{
		Components: map[string]CanvasComponent{
			"begin": {
				Obj:        CanvasComponentObj{ComponentName: "Begin", Params: map[string]any{}},
				Downstream: []string{"dedup"},
			},
			"dedup": {
				Obj: CanvasComponentObj{ComponentName: "ListOperations", Params: map[string]any{
					"query": "begin@items", "operations": "drop_duplicates",
				}},
				Upstream: []string{"begin"},
			},
		},
		Path: []string{"begin", "dedup"},
	}
	var items []any
	err := json.Unmarshal([]byte(`[
		{"id":1}, ["id",1], {"id":1}, ["id",1],
		{"name":"item","value":{}}, {"name":"item","value":[]}, {"value":{},"name":"item"},
		{}, [], {}
	]`), &items)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	compiled, err := Compile(ctx, dsl)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	state := NewCanvasState("run-list-dedup", "task-list-dedup")
	if _, err := compiled.Workflow.Invoke(withState(ctx, state), map[string]any{"items": items}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	want := []any{items[0], items[1], items[4], items[5], items[7], items[8]}
	for field, expected := range map[string]any{
		"result": want,
		"first":  want[0],
		"last":   want[len(want)-1],
	} {
		got, err := state.GetVar("dedup@" + field)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Errorf("%s = %#v, want %#v", field, got, expected)
		}
	}
}
