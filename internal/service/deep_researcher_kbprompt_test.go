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

package service

import (
	"strings"
	"testing"

	"ragflow/internal/tokenizer"
)

func TestDeepResearchKBPromptKeepsOnlyChunksWithinBudget(t *testing.T) {
	first := strings.Repeat("alpha ", 60)
	second := strings.Repeat("beta ", 60)
	budget := tokenizer.NumTokensFromString(first) + tokenizer.NumTokensFromString(second)/2
	maxTokens := int(float64(budget)/0.97) + 1

	cases := []struct {
		name      string
		chunks    []map[string]interface{}
		maxTokens int
		want      []string
	}{
		{
			name: "chunk crossing the budget is left out",
			chunks: []map[string]interface{}{
				{"content_with_weight": first}, {"content_with_weight": second},
			},
			maxTokens: maxTokens,
			want:      []string{first},
		},
		{
			name:      "lone chunk larger than the budget is left out",
			chunks:    []map[string]interface{}{{"content_with_weight": first + second}},
			maxTokens: maxTokens,
			want:      nil,
		},
		{
			name: "empty chunk takes no slot from a later one",
			chunks: []map[string]interface{}{
				{"content_with_weight": ""}, {"content_with_weight": first}, {"content_with_weight": second},
			},
			maxTokens: 100000,
			want:      []string{first, second},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := kbPrompt(map[string]interface{}{"chunks": tc.chunks}, tc.maxTokens, false)
			if len(got) != len(tc.want) {
				t.Fatalf("kept %d blocks, want %d: %q", len(got), len(tc.want), got)
			}
			for i, content := range tc.want {
				if !strings.HasSuffix(got[i], "└── Content:\n"+content) {
					t.Errorf("block %d = %q, want content %q", i, got[i], content)
				}
			}
		})
	}
}
