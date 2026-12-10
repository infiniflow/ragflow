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

package engine

import "testing"

// stubEngine satisfies DocEngine by embedding the interface: only GetType is
// exercised by Type, so the remaining methods can stay nil.
type stubEngine struct {
	DocEngine
	engineType string
}

func (s stubEngine) GetType() string { return s.engineType }

func TestType(t *testing.T) {
	cases := []struct {
		name string
		doc  DocEngine
		want EngineType
	}{
		{"nil engine", nil, EngineType("unknown")},
		{"elasticsearch", stubEngine{engineType: "elasticsearch"}, EngineElasticsearch},
		{"oceanbase", stubEngine{engineType: "oceanbase"}, EngineOceanBase},
		{"vastbase", stubEngine{engineType: "vastbase"}, EngineVastbase},
		{"arbitrary type passes through", stubEngine{engineType: "custom"}, EngineType("custom")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Type(tc.doc); got != tc.want {
				t.Errorf("Type = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIsOceanBaseFamily(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"oceanbase", true},
		{"seekdb", true},
		{"elasticsearch", false},
		{"opensearch", false},
		{"infinity", false},
		{"vastbase", false},
		{"serenedb", false},
		{"empty", false},
		{"case sensitive", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.name
			if name == "case sensitive" {
				name = "OceanBase"
			}
			if got := IsOceanBaseFamily(name); got != tc.want {
				t.Errorf("IsOceanBaseFamily(%q) = %v, want %v", name, got, tc.want)
			}
		})
	}
}

func TestIsVastbase(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"vastbase", true},
		{"oceanbase", false},
		{"seekdb", false},
		{"elasticsearch", false},
		{"opensearch", false},
		{"infinity", false},
		{"serenedb", false},
		{"empty", false},
		{"case sensitive", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.name
			if name == "case sensitive" {
				name = "Vastbase"
			}
			if got := IsVastbase(name); got != tc.want {
				t.Errorf("IsVastbase(%q) = %v, want %v", name, got, tc.want)
			}
		})
	}
}
