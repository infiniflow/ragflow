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

package chunk

import (
	"encoding/json"
	"strings"
	"testing"
)

// runFilter builds a postprocess operator whose only stage is the filter, runs
// it over the given chunk contents, and returns the resulting contents in order.
func runFilter(t *testing.T, filter map[string]interface{}, contents ...string) []string {
	t.Helper()
	op, err := NewPostprocessOperator(map[string]interface{}{"filter": filter})
	if err != nil {
		t.Fatalf("NewPostprocessOperator returned error: %v", err)
	}
	ctx := &ChunkContext{SplitChunks: make([]ChunkData, len(contents))}
	for i, c := range contents {
		ctx.SplitChunks[i] = ChunkData{Content: c, Index: i}
	}
	if err := op.Execute(ctx); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	out := make([]string, len(ctx.ResultChunks))
	for i, c := range ctx.ResultChunks {
		out[i] = c.Content
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFilterLengthBounds(t *testing.T) {
	got := runFilter(t, map[string]interface{}{
		"min_length": float64(2),
	}, "a", "bb", "cccc", "ddddd")
	want := []string{"bb", "cccc", "ddddd"}
	if !eq(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFilterDropEmpty(t *testing.T) {
	got := runFilter(t, map[string]interface{}{
		"drop_empty": true,
	}, "keep", "   ", "", "\n\t", "also")
	want := []string{"keep", "also"}
	if !eq(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFilterDropDuplicatesPreservesFirst(t *testing.T) {
	got := runFilter(t, map[string]interface{}{
		"drop_duplicates": true,
	}, "a", "b", "a", "c", "b", "a")
	want := []string{"a", "b", "c"}
	if !eq(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFilterDropEmptyAndDuplicatesCombined(t *testing.T) {
	got := runFilter(t, map[string]interface{}{
		"drop_empty":      true,
		"drop_duplicates": true,
	}, "x", "  ", "x", "y", "")
	want := []string{"x", "y"}
	if !eq(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFilterDuplicatesAreContentExact(t *testing.T) {
	// Differing whitespace => distinct content => both kept.
	got := runFilter(t, map[string]interface{}{
		"drop_duplicates": true,
	}, "a", "a ", "a")
	want := []string{"a", "a "}
	if !eq(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNewPostprocessOperatorParsesFilterFlags(t *testing.T) {
	op, err := NewPostprocessOperator(map[string]interface{}{
		"filter": map[string]interface{}{
			"min_length":      float64(3),
			"drop_empty":      true,
			"drop_duplicates": true,
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if op.filter == nil {
		t.Fatal("filter config not parsed")
	}
	if op.filter.MinLength != 3 || !op.filter.DropEmpty || !op.filter.DropDuplicates {
		t.Errorf("parsed filter = %+v, want min_length=3 drop_empty=true drop_duplicates=true", *op.filter)
	}
	// The new flags must surface in String() for plan explainability.
	s := op.String()
	if !strings.Contains(s, "drop_empty: true") || !strings.Contains(s, "drop_duplicates: true") {
		t.Errorf("String() missing filter flags:\n%s", s)
	}
}

// runMerge builds a postprocess operator whose only stage is the merge, runs it
// over the given chunk contents, and returns the resulting contents in order.
func runMerge(t *testing.T, target int, contents ...string) []string {
	t.Helper()
	op, err := NewPostprocessOperator(map[string]interface{}{
		"merge": map[string]interface{}{"target_size": float64(target)},
	})
	if err != nil {
		t.Fatalf("NewPostprocessOperator returned error: %v", err)
	}
	ctx := &ChunkContext{SplitChunks: make([]ChunkData, len(contents))}
	for i, c := range contents {
		ctx.SplitChunks[i] = ChunkData{Content: c, Index: i}
	}
	if err := op.Execute(ctx); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	out := make([]string, len(ctx.ResultChunks))
	for i, c := range ctx.ResultChunks {
		out[i] = c.Content
	}
	return out
}

// TestMergeChunksTargetCountsRunes pins the merge budget unit: target_size and
// the per-chunk overflow check are documented in runes (ChunkOptions.
// FilterMinLength, len([]rune(c.Content)) >= target), so the running total must
// accumulate runes too. Mixing builder byte length with rune length makes CJK
// text flush early: every merged chunk stays far below target_size.
func TestMergeChunksTargetCountsRunes(t *testing.T) {
	// Three 4-rune chunks; joining separator adds 1 rune per join.
	// Budget 12 runes: chunk1+chunk2 = 4+1+4 = 9 fits; adding chunk3 would
	// reach 14, so the merge must flush after two chunks.
	got := runMerge(t, 12, "甲乙丙丁", "戊己庚辛", "壬癸子丑")
	want := []string{"甲乙丙丁 戊己庚辛", "壬癸子丑"}
	if !eq(got, want) {
		t.Fatalf("merge budget must count runes, not bytes: got %q, want %q", got, want)
	}
}

// TestMergeChunksASCIIBehaviourUnchanged asserts the rune-accounting fix leaves
// ASCII (1 byte per rune) behaviour identical.
func TestMergeChunksASCIIBehaviourUnchanged(t *testing.T) {
	got := runMerge(t, 12, "abcd", "efgh", "ijkl")
	want := []string{"abcd efgh", "ijkl"}
	if !eq(got, want) {
		t.Fatalf("ASCII merge behaviour changed: got %q, want %q", got, want)
	}
}

// TestMergeChunksOversizeUnitStandsAloneCJK keeps the single-chunk overflow
// path covered for multi-byte text; the overflow check is rune-based already.
func TestMergeChunksOversizeUnitStandsAloneCJK(t *testing.T) {
	got := runMerge(t, 4, "甲乙丙丁", "戊己庚辛")
	want := []string{"甲乙丙丁", "戊己庚辛"}
	if !eq(got, want) {
		t.Fatalf("oversize CJK unit must stand alone: got %q, want %q", got, want)
	}
}

func TestNewPostprocessOperatorAcceptsIntTypes(t *testing.T) {
	op, err := NewPostprocessOperator(map[string]interface{}{
		"merge":  map[string]interface{}{"target_size": 12},
		"filter": map[string]interface{}{"min_length": 3},
	})
	if err != nil {
		t.Fatalf("NewPostprocessOperator returned error: %v", err)
	}
	if op.merge == nil || op.merge.TargetSize != 12 {
		t.Fatalf("merge = %+v, want TargetSize=12", op.merge)
	}
	if op.filter == nil || op.filter.MinLength != 3 {
		t.Fatalf("filter = %+v, want MinLength=3", op.filter)
	}

	if _, err := NewPostprocessOperator(map[string]interface{}{
		"merge": map[string]interface{}{"target_size": "bad"},
	}); err == nil {
		t.Fatal("expected error for non-numeric target_size")
	}
	if _, err := NewPostprocessOperator(map[string]interface{}{
		"filter": map[string]interface{}{"min_length": "bad"},
	}); err == nil {
		t.Fatal("expected error for non-numeric min_length")
	}

	numOp, err := NewPostprocessOperator(map[string]interface{}{
		"merge":  map[string]interface{}{"target_size": json.Number("15")},
		"filter": map[string]interface{}{"min_length": json.Number("4")},
	})
	if err != nil {
		t.Fatalf("NewPostprocessOperator rejected json.Number: %v", err)
	}
	if numOp.merge == nil || numOp.merge.TargetSize != 15 {
		t.Fatalf("merge = %+v, want TargetSize=15", numOp.merge)
	}
	if numOp.filter == nil || numOp.filter.MinLength != 4 {
		t.Fatalf("filter = %+v, want MinLength=4", numOp.filter)
	}

	for _, invalid := range []any{true, false, nil} {
		if _, err := NewPostprocessOperator(map[string]interface{}{
			"merge": map[string]interface{}{"target_size": invalid},
		}); err == nil {
			t.Fatalf("expected error for target_size=%#v", invalid)
		}
		if _, err := NewPostprocessOperator(map[string]interface{}{
			"filter": map[string]interface{}{"min_length": invalid},
		}); err == nil {
			t.Fatalf("expected error for min_length=%#v", invalid)
		}
	}
}

func TestMergeChunksDoesNotMutateInputMetadata(t *testing.T) {
	op, err := NewPostprocessOperator(map[string]interface{}{
		"merge": map[string]interface{}{"target_size": 50},
	})
	if err != nil {
		t.Fatalf("NewPostprocessOperator returned error: %v", err)
	}

	firstMeta := map[string]interface{}{"source": "a", "shared": "first"}
	secondMeta := map[string]interface{}{"shared": "second", "extra": "b"}
	ctx := &ChunkContext{
		SplitChunks: []ChunkData{
			{Content: "one", Index: 0, Metadata: firstMeta},
			{Content: "two", Index: 1, Metadata: secondMeta},
		},
	}
	if err := op.Execute(ctx); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if firstMeta["shared"] != "first" {
		t.Fatalf("input metadata mutated: shared=%v, want first", firstMeta["shared"])
	}
	if _, leaked := firstMeta["extra"]; leaked {
		t.Fatalf("input metadata gained merged key extra: %v", firstMeta)
	}
	if len(ctx.ResultChunks) != 1 || ctx.ResultChunks[0].Metadata["extra"] != "b" {
		t.Fatalf("merged chunk metadata = %+v, want extra=b", ctx.ResultChunks)
	}
}

// Postprocess re-indexes the chunks it emits. Size is the chunk's length in
// runes everywhere else in this package: splitByLength fills it with a rune
// count, merge compares it against a rune budget, and filter applies a rune
// min_length. Re-indexing used len() on the string, i.e. bytes, so a CJK chunk
// came back three times longer than it is.
func TestPostprocessSizeCountsRunes(t *testing.T) {
	op, err := NewPostprocessOperator(map[string]interface{}{"filter": map[string]interface{}{"min_length": float64(1)}})
	if err != nil {
		t.Fatalf("NewPostprocessOperator returned error: %v", err)
	}
	ctx := &ChunkContext{SplitChunks: []ChunkData{{Content: "知识点", Index: 0}}}
	if err := op.Execute(ctx); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if got := ctx.ResultChunks[0].Size; got != 3 {
		t.Errorf("Size = %d, want 3", got)
	}
}
