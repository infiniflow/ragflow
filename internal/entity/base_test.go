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

package entity

import (
	"testing"
)

func TestJSONMapScan(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input any
		want  map[string]any
	}{
		{"nil", nil, nil},
		{"empty string", "", nil},
		{"object bytes", []byte(`{"k":"v"}`), map[string]any{"k": "v"}},
		{"object string", `{"k":"v"}`, map[string]any{"k": "v"}},
		{"quoted object string", `"{\"k\":\"v\"}"`, map[string]any{"k": "v"}},
		{"quoted object bytes", []byte(`"{\"k\":\"v\"}"`), map[string]any{"k": "v"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var j JSONMap
			if err := j.Scan(tt.input); err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if len(j) != len(tt.want) {
				t.Fatalf("got %v, want %v", j, tt.want)
			}
			for k, v := range tt.want {
				if j[k] != v {
					t.Fatalf("key %q got %v want %v", k, j[k], v)
				}
			}
		})
	}
}
