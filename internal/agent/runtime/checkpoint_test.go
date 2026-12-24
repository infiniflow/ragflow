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

package runtime

import (
	"encoding/json"
	"testing"
)

func TestUnmarshalCheckpointJSONTypedContainers(t *testing.T) {
	type item struct {
		ID      uint64         `json:"id"`
		Count   json.Number    `json:"count"`
		Dynamic map[string]any `json:"dynamic"`
	}
	var values []item
	err := UnmarshalCheckpointJSON([]byte(`[{"id":11099848653006015581,"count":2,"dynamic":{"ids":[11099848653006015581,-9007199254740992],"count":2,"score":1.5,"none":null}}]`), &values)
	if err != nil {
		t.Fatal(err)
	}
	if values[0].ID != uint64(11099848653006015581) {
		t.Fatalf("typed ID = %d", values[0].ID)
	}
	if values[0].Count != json.Number("2") {
		t.Fatalf("typed json.Number = %#v", values[0].Count)
	}
	dynamic := values[0].Dynamic
	ids := dynamic["ids"].([]any)
	if ids[0] != json.Number("11099848653006015581") || ids[1] != json.Number("-9007199254740992") {
		t.Fatalf("dynamic IDs = %#v", ids)
	}
	if dynamic["count"] != float64(2) || dynamic["score"] != float64(1.5) || dynamic["none"] != nil {
		t.Fatalf("dynamic fields = %#v", dynamic)
	}
}

func TestUnmarshalCheckpointJSONRejectsMalformedNumbersAndTrailingData(t *testing.T) {
	// 1e999 is a syntactically valid JSON number whose magnitude merely
	// exceeds float64's range, so it is preserved (not rejected) — see
	// TestUnmarshalCheckpointJSONKeepsOutOfRangeNumbers. What stays rejected
	// here is what a JSON decoder refuses (trailing data) — the class of
	// input that must never enter the canvas state.
	for _, input := range []string{`{"value":1} {"value":2}`, `{"value":1} garbage`} {
		t.Run(input, func(t *testing.T) {
			var value map[string]any
			if err := UnmarshalCheckpointJSON([]byte(input), &value); err == nil {
				t.Fatalf("accepted %s", input)
			}
		})
	}
	var value any
	if err := UnmarshalCheckpointJSON([]byte("42 \n\t"), &value); err != nil || value != float64(42) {
		t.Fatalf("whitespace: %v, %v", value, err)
	}
}

// TestUnmarshalCheckpointJSONKeepsOutOfRangeNumbers pins the Iteration
// resume path: a loop body that stores an out-of-range exponent
// (`1e400`) must not abort the next snapshot→restore cycle, even when
// the iteration never reads that field. The Parallel expansion clones
// the whole parent state through CanvasState.UnmarshalJSON, so one
// unvisited oversized literal used to fail the clone — and with it the
// entire item — with "checkpoint: decode number ... value out of
// range". A range complaint is not a syntax complaint: the digits are
// a perfectly good JSON number, so the value keeps its json.Number
// identity instead of degrading to float64 (+Inf would lie).
func TestUnmarshalCheckpointJSONKeepsOutOfRangeNumbers(t *testing.T) {
	for _, literal := range []string{"1e400", "1e999", "-1e400"} {
		t.Run(literal, func(t *testing.T) {
			var value map[string]any
			if err := UnmarshalCheckpointJSON([]byte(`{"value":`+literal+`}`), &value); err != nil {
				t.Fatalf("UnmarshalCheckpointJSON(1e400-class): %v", err)
			}
			number, ok := value["value"].(json.Number)
			if !ok {
				t.Fatalf("value = %#v (%T), want the preserved json.Number", value["value"], value["value"])
			}
			if number.String() != literal {
				t.Fatalf("value = %s, want the exact digits %s", number, literal)
			}
		})
	}
	// A small exponent still degrades to float64 (ordinary dynamic number).
	var small map[string]any
	if err := UnmarshalCheckpointJSON([]byte(`{"value":1.5}`), &small); err != nil {
		t.Fatal(err)
	}
	if small["value"] != float64(1.5) {
		t.Fatalf("1.5 = %#v, want float64", small["value"])
	}
}
