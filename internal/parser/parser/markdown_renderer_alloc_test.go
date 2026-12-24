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

//go:build !race

package parser

import (
	"context"
	"testing"
)

// Baseline allocates 4582 per parse for a 20-table document; reusing the
// renderer removes roughly 15 per table. The budget is deliberately loose to
// absorb allocator drift across Go versions; BenchmarkMarkdownTableRender
// records the exact figure and is the precise regression guard. This test is
// excluded under -race, whose instrumentation inflates allocation counts.
const rendererAllocBudget = 4500.0

// TestMarkdownRendererReuse_Allocations guards the per-table render path: a
// renderer must be reused instead of constructed fresh for every table.
func TestMarkdownRendererReuse_Allocations(t *testing.T) {
	data := buildTablesMarkdown(20)
	ctx := context.Background()
	p, _ := NewMarkdownParser(GoMarkdown)
	allocs := testing.AllocsPerRun(20, func() {
		p.ParseWithResult(ctx, "tables.md", data)
	})
	if allocs > rendererAllocBudget {
		t.Fatalf("allocs per parse = %f, want <= %f (renderer reused across tables)", allocs, rendererAllocBudget)
	}
}
