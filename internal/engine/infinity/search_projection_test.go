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

package infinity

import (
	"strings"
	"testing"

	"ragflow/internal/engine/types"
)

func countColumn(columns []string, target string) int {
	n := 0
	for _, column := range columns {
		if column == target {
			n++
		}
	}
	return n
}

func TestSearchOutputColumnsDoesNotAutoProjectVectorColumn(t *testing.T) {
	tests := []struct {
		name           string
		req            *types.SearchRequest
		hasTextMatch   bool
		hasVectorMatch bool
	}{
		{
			name:           "dense only, default projection",
			req:            &types.SearchRequest{},
			hasVectorMatch: true,
		},
		{
			name:           "hybrid, default projection",
			req:            &types.SearchRequest{},
			hasTextMatch:   true,
			hasVectorMatch: true,
		},
		{
			name: "dense with explicit SelectFields that omit vector column",
			req: &types.SearchRequest{SelectFields: []string{
				"id", "content_with_weight", "docnm_kwd", "doc_id", "kb_id", "_score",
			}},
			hasVectorMatch: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			columns := buildSearchOutputColumns(tt.req, false, false, tt.hasTextMatch, tt.hasVectorMatch)
			for _, column := range columns {
				if strings.HasPrefix(column, "q_") && strings.HasSuffix(column, "_vec") {
					t.Fatalf("unexpected implicit vector column %q in %v", column, columns)
				}
			}
		})
	}
}

func TestSearchOutputColumnsReturnsExplicitVectorColumn(t *testing.T) {
	tests := []struct {
		name         string
		selectFields []string
		wantVector   string
	}{
		{
			name:         "exact dimension column with dense match",
			selectFields: []string{"id", "content_with_weight", "q_1024_vec"},
			wantVector:   "q_1024_vec",
		},
		{
			name:         "exact dimension column without dense match",
			selectFields: []string{"id", "q_1024_vec"},
			wantVector:   "q_1024_vec",
		},
		{
			name:         "pattern is kept for per-table wildcard expansion",
			selectFields: []string{"id", "q_*_vec"},
			wantVector:   "q_*_vec",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &types.SearchRequest{SelectFields: tt.selectFields}
			columns := buildSearchOutputColumns(req, false, false, true, true)
			if got := countColumn(columns, tt.wantVector); got != 1 {
				t.Fatalf("column %q count = %d, want 1 (columns=%v)", tt.wantVector, got, columns)
			}
		})
	}
}

func TestSearchOutputColumnsScorePseudoColumn(t *testing.T) {
	denseOnly := buildSearchOutputColumns(&types.SearchRequest{}, false, false, false, true)
	if countColumn(denseOnly, "similarity()") != 1 {
		t.Fatalf("dense-only projection missing similarity(): %v", denseOnly)
	}
	if countColumn(denseOnly, "score()") != 0 {
		t.Fatalf("dense-only projection must not project score(): %v", denseOnly)
	}

	hybrid := buildSearchOutputColumns(&types.SearchRequest{}, false, false, true, true)
	if countColumn(hybrid, "score()") != 1 {
		t.Fatalf("hybrid projection missing score(): %v", hybrid)
	}
	if countColumn(hybrid, "similarity()") != 0 {
		t.Fatalf("hybrid projection must not project similarity(): %v", hybrid)
	}
}
