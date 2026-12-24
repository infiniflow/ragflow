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

import "testing"

func TestNormalizeWikiTopicPath(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "flat", input: "蜀汉人物", want: "蜀汉人物"},
		{name: "nested", input: " 三国演义 / 人物 / 蜀汉人物 ", want: "三国演义/人物/蜀汉人物"},
		{name: "empty segments", input: "三国演义//人物/", want: "三国演义/人物"},
		{name: "spaces", input: "Three   Kingdoms / Major  Figures", want: "Three Kingdoms/Major Figures"},
		{name: "depth", input: "History/China/Three Kingdoms/People", want: "History/China/Three Kingdoms/People"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeWikiTopicPath(tt.input); got != tt.want {
				t.Fatalf("NormalizeWikiTopicPath(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestWikiTopicLeaf(t *testing.T) {
	if got := WikiTopicLeaf("三国演义 / 人物 / 蜀汉人物"); got != "蜀汉人物" {
		t.Fatalf("WikiTopicLeaf() = %q, want %q", got, "蜀汉人物")
	}
}
