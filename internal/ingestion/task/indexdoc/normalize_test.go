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

package indexdoc

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

func mustNormalizeChunks(t *testing.T, output map[string]any) []map[string]any {
	t.Helper()
	rows, err := NormalizeChunks(output)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestNormalizeChunksRejectsInvalidMetadata(t *testing.T) {
	input := map[string]any{"chunks": []map[string]any{{"text": "first"}, {"extra": "{bad"}}}
	if rows, err := NormalizeChunks(input); err == nil || rows != nil {
		t.Fatalf("malformed checkpoint returned rows=%v err=%v", rows, err)
	}
}

func TestNormalizeChunks_ChunksFormat(t *testing.T) {
	input := map[string]any{
		"chunks": []map[string]any{
			{"text": "hello", "doc_type_kwd": "text"},
			{"text": "world", "doc_type_kwd": "text"},
		},
	}
	result := mustNormalizeChunks(t, input)
	if len(result) != 2 {
		t.Fatalf("len = %d, want 2", len(result))
	}
	if result[0]["text"] != "hello" {
		t.Errorf("result[0][\"text\"] = %q, want \"hello\"", result[0]["text"])
	}
}

// TestNormalizeChunks_TypedChunkDocCarrier: once a chunker/tokenizer emits the
// typed []ChunkDoc carrier, NormalizeChunks must bridge it to the map wire form
// instead of silently dropping every chunk (which would yield zero index
// writes).
func TestNormalizeChunks_TypedChunkDocCarrier(t *testing.T) {
	first := schema.ChunkDoc{Text: "typed-a", ID: "1"}
	first.SetField("q_2_vec", []float64{1, 2})
	input := map[string]any{
		"chunks": []schema.ChunkDoc{
			first,
			{Text: "typed-b", ID: "2"},
		},
	}
	result := mustNormalizeChunks(t, input)
	if len(result) != 2 {
		t.Fatalf("len = %d, want 2 (typed []ChunkDoc carrier)", len(result))
	}
	if !slices.Equal(result[0]["q_2_vec"].([]float64), []float64{1, 2}) {
		t.Fatalf("decoded vector = %v", result[0]["q_2_vec"])
	}
	if result[0]["text"] != "typed-a" {
		t.Errorf("result[0][\"text\"] = %q, want \"typed-a\"", result[0]["text"])
	}
}

// TestNormalizeChunks_PreservesAnyCarrierFields locks the legacy []any-of-map
// carrier path: such a carrier must be preserved verbatim (matching the
// historical toChunkMaps behavior), NOT round-tripped through ChunkDoc. The
// ChunkDoc round-trip drops non-ChunkDoc fields (e.g. content_with_weight) and
// forces an empty "text" key, which the index path would then persist as an
// empty content_with_weight.
func TestNormalizeChunks_PreservesAnyCarrierFields(t *testing.T) {
	input := map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "content_with_weight": "hello world"},
			map[string]any{"id": "c2", "text": "body", "content_with_weight": "rich text"},
		},
	}
	result := mustNormalizeChunks(t, input)
	if len(result) != 2 {
		t.Fatalf("len = %d, want 2", len(result))
	}
	if result[0]["content_with_weight"] != "hello world" {
		t.Errorf("result[0] content_with_weight lost: %+v", result[0])
	}
	if _, hasText := result[0]["text"]; hasText {
		t.Errorf("result[0] must not gain a spurious empty text key: %+v", result[0])
	}
	if result[1]["text"] != "body" || result[1]["content_with_weight"] != "rich text" {
		t.Errorf("result[1] fields lost: %+v", result[1])
	}
}

func TestNormalizeChunks_JSONFormat(t *testing.T) {
	row := map[string]any{"text": "section 1", "doc_type_kwd": "text"}
	for _, items := range []any{[]map[string]any{row}, []any{row}} {
		result := mustNormalizeChunks(t, map[string]any{"json": items})
		if len(result) != 1 || result[0]["text"] != "section 1" {
			t.Errorf("%T normalized to %v", items, result)
		}
	}
}

// An empty (non-nil) []parser.DocItem under "json" is a present result and
// must take precedence over markdown, matching the historical
// []map[string]any empty-slice behavior (which returned no chunks, not the
// markdown text). Regression guard for the len(docs) > 0 guard that skipped
// the typed json branch for an empty slice.
func TestNormalizeChunks_EmptyDocItemSlicePrecedence(t *testing.T) {
	input := map[string]any{
		"json":     []parser.DocItem{},
		"markdown": "# heading",
	}
	result := mustNormalizeChunks(t, input)
	if result == nil {
		t.Fatalf("expected empty (non-nil) slice, got nil")
	}
	if len(result) != 0 {
		t.Fatalf("len = %d, want 0 (json present, takes precedence over markdown)", len(result))
	}
}

func TestNormalizeChunks_TextFields(t *testing.T) {
	for field, text := range map[string]string{"markdown": "# Title\n\nContent", "text": "plain text", "html": "<p>Hello</p>"} {
		result := mustNormalizeChunks(t, map[string]any{field: text})
		if len(result) != 1 || result[0]["text"] != text {
			t.Errorf("%s normalized to %v", field, result)
		}
	}
}

func TestNormalizeChunks_EmptyOutput(t *testing.T) {
	result := mustNormalizeChunks(t, map[string]any{})
	if result != nil {
		t.Errorf("expected nil for empty input, got %v", result)
	}
}

func TestNormalizeChunks_EmptyMarkdown(t *testing.T) {
	result := mustNormalizeChunks(t, map[string]any{"markdown": ""})
	if result != nil {
		t.Errorf("expected nil for empty markdown, got %v", result)
	}
}

func TestNormalizeChunks_EmptyText(t *testing.T) {
	result := mustNormalizeChunks(t, map[string]any{"text": ""})
	if result != nil {
		t.Errorf("expected nil for empty text, got %v", result)
	}
}

func TestNormalizeChunks_EmptyHTML(t *testing.T) {
	result := mustNormalizeChunks(t, map[string]any{"html": ""})
	if result != nil {
		t.Errorf("expected nil for empty html, got %v", result)
	}
}

func TestNormalizeChunks_EmptyChunksList(t *testing.T) {
	result := mustNormalizeChunks(t, map[string]any{"chunks": []map[string]any{}})
	if len(result) != 0 {
		t.Errorf("expected empty slice, got len=%d", len(result))
	}
}

func TestNormalizeChunks_EmptyJSONList(t *testing.T) {
	result := mustNormalizeChunks(t, map[string]any{"json": []map[string]any{}})
	if len(result) != 0 {
		t.Errorf("expected empty slice, got len=%d", len(result))
	}
}

func TestNormalizeChunks_Priority(t *testing.T) {
	t.Run("chunks over json", func(t *testing.T) {
		input := map[string]any{
			"chunks": []map[string]any{{"text": "from chunks"}},
			"json":   []map[string]any{{"text": "from json"}},
		}
		result := mustNormalizeChunks(t, input)
		if result[0]["text"] != "from chunks" {
			t.Errorf("chunks should win: got %q", result[0]["text"])
		}
	})

	t.Run("json over markdown", func(t *testing.T) {
		input := map[string]any{
			"json":     []map[string]any{{"text": "from json"}},
			"markdown": "from markdown",
		}
		result := mustNormalizeChunks(t, input)
		if result[0]["text"] != "from json" {
			t.Errorf("json should win: got %q", result[0]["text"])
		}
	})

	t.Run("markdown over text", func(t *testing.T) {
		input := map[string]any{
			"markdown": "from markdown",
			"text":     "from text",
		}
		result := mustNormalizeChunks(t, input)
		text, ok := result[0]["text"].(string)
		if !ok {
			t.Fatalf("text should be string, got %T", result[0]["text"])
		}
		if text != "from markdown" {
			t.Errorf("markdown should win: got %q", text)
		}
	})
}

func TestNormalizeChunks_DoesNotMutateInput(t *testing.T) {
	original := []map[string]any{{"text": "original"}}
	input := map[string]any{"chunks": original}
	result := mustNormalizeChunks(t, input)
	result[0]["text"] = "modified"
	if original[0]["text"] != "original" {
		t.Error("normalization should not mutate the input row")
	}
}

func TestCloneChunksForIndex_PreservesNil(t *testing.T) {
	if CloneChunksForIndex(nil) != nil {
		t.Fatal("nil input should remain nil")
	}
}

func TestNormalizeChunks_SharesOnlyDenseVectors(t *testing.T) {
	vec := []float64{0.1, 0.2, 0.3}
	row := map[string]any{"text": "hello", "q_3_vec": vec}
	for _, input := range []map[string]any{
		{"chunks": []map[string]any{row}},
		{"chunks": []any{row}},
		{"json": []map[string]any{row}},
		{"json": []any{row}},
	} {
		got := mustNormalizeChunks(t, input)[0]
		shared := got["q_3_vec"].([]float64)
		if len(shared) != len(vec) || &shared[0] != &vec[0] {
			t.Fatal("expected a shared vector")
		}
		got["q_3_vec"] = []float64{4, 5, 6}
		delete(got, "text")
		if row["text"] != "hello" || &row["q_3_vec"].([]float64)[0] != &vec[0] {
			t.Fatal("editing the index row changed the input")
		}
	}
}

func TestNormalizeChunks_CopiesMutableSlices(t *testing.T) {
	row := map[string]any{
		"positions": []float64{1, 2, 3, 4, 5}, "scores": []float64{1, 2},
		"q_3_vec": []float64{1, 2}, "q_bad_vec": []float64{1}, "q_1_vec_n": []float64{1},
		"q_0_vec": []float64(nil), "q_2_vec": []float64{},
		"pages": []int{1}, "keywords": []string{"foo"},
	}
	got := mustNormalizeChunks(t, map[string]any{"chunks": []map[string]any{row}})[0]
	for _, key := range []string{"positions", "scores", "q_3_vec", "q_bad_vec", "q_1_vec_n"} {
		got[key].([]float64)[0] = 9
		if row[key].([]float64)[0] != 1 {
			t.Errorf("%s unexpectedly shared with input", key)
		}
	}
	for _, key := range []string{"q_0_vec", "q_2_vec"} {
		if v := got[key].([]float64); v == nil || len(v) != 0 {
			t.Errorf("%s = %#v, want non-nil empty slice", key, v)
		}
	}
	got["pages"].([]int)[0] = 2
	got["keywords"].([]string)[0] = "bar"
	if row["pages"].([]int)[0] != 1 || row["keywords"].([]string)[0] != "foo" {
		t.Fatal("editing a flat slice changed the input")
	}
}

func TestNormalizeChunks_ConcurrentReaders(t *testing.T) {
	vec := []float64{1, 2, 3}
	want := slices.Clone(vec)
	row := map[string]any{"text": "hello", "q_3_vec": vec}
	input := map[string]any{"chunks": []map[string]any{row}}
	for _, docID := range []string{"doc-a", "doc-b", "doc-c", "doc-d"} {
		t.Run(docID, func(t *testing.T) {
			t.Parallel()
			rows := mustNormalizeChunks(t, input)
			if _, err := ProcessChunksForPipeline(rows, docID, "test.txt", time.Now()); err != nil {
				t.Fatal(err)
			}
			if rows[0]["doc_id"] != docID || row["doc_id"] != nil || !slices.Equal(rows[0]["q_3_vec"].([]float64), want) {
				t.Fatal("post-processing changed a shared input or mixed up documents")
			}
		})
	}
}

func BenchmarkNormalizeChunks(b *testing.B) {
	for _, name := range []string{"text", "vector1024"} {
		b.Run(name, func(b *testing.B) {
			rows := make([]map[string]any, 1024)
			for i := range rows {
				rows[i] = map[string]any{"text": "hello"}
				if name == "vector1024" {
					rows[i]["q_1024_vec"] = make([]float64, 1024)
				}
			}
			input := map[string]any{"chunks": rows}
			b.ReportAllocs()
			for b.Loop() {
				rows, err := NormalizeChunks(input)
				if err != nil {
					b.Fatal(err)
				}
				runtime.KeepAlive(rows)
			}
		})
	}
}

func TestNormalizeChunks_NilInput(t *testing.T) {
	result := mustNormalizeChunks(t, nil)
	if result != nil {
		t.Errorf("expected nil for nil input, got %v", result)
	}
}

func TestGetChunkTextString_ReturnsErrorOnNonString(t *testing.T) {
	chunk := map[string]any{"text": []string{"bad-shape"}}
	if _, err := GetChunkTextString(chunk); err == nil {
		t.Fatal("expected error when chunk[text] is not a string")
	}
}
func TestGetEmbeddingTokenConsumption_Int(t *testing.T) {
	input := map[string]any{EmbeddingTokenConsumptionKey: 42}
	result := GetEmbeddingTokenConsumption(input)
	if result != 42 {
		t.Errorf("got %d, want 42", result)
	}
}
func TestGetEmbeddingTokenConsumption_Float64(t *testing.T) {
	input := map[string]any{EmbeddingTokenConsumptionKey: float64(42)}
	result := GetEmbeddingTokenConsumption(input)
	if result != 42 {
		t.Errorf("got %d, want 42", result)
	}
}
func TestGetEmbeddingTokenConsumption_MissingKey(t *testing.T) {
	result := GetEmbeddingTokenConsumption(map[string]any{})
	if result != 0 {
		t.Errorf("got %d, want 0", result)
	}
}
func TestGetEmbeddingTokenConsumption_NilMap(t *testing.T) {
	result := GetEmbeddingTokenConsumption(nil)
	if result != 0 {
		t.Errorf("got %d, want 0", result)
	}
}
func TestGetEmbeddingTokenConsumption_WrongType(t *testing.T) {
	input := map[string]any{EmbeddingTokenConsumptionKey: "not a number"}
	result := GetEmbeddingTokenConsumption(input)
	if result != 0 {
		t.Errorf("got %d, want 0", result)
	}
}
func TestGetEmbeddingTokenConsumption_Zero(t *testing.T) {
	input := map[string]any{EmbeddingTokenConsumptionKey: 0}
	result := GetEmbeddingTokenConsumption(input)
	if result != 0 {
		t.Errorf("got %d, want 0", result)
	}
}

func TestCopyChunkMetadataAndVectors(t *testing.T) {
	row := map[string]any{"extra": map[string]any{"ids": []string{"a"}}, "q_1_vec": []float32{0.5}}
	cloned := CloneChunksForIndex([]map[string]any{row})[0]
	cloned["extra"].(map[string]any)["ids"].([]string)[0] = "b"
	cloned["q_1_vec"].([]float32)[0] = 1
	if row["extra"].(map[string]any)["ids"].([]string)[0] != "a" || row["q_1_vec"].([]float32)[0] != 0.5 {
		t.Fatal("index edits mutated upstream data")
	}
}
