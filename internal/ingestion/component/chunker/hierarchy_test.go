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

package chunker

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component/schema"
)

func TestHierarchyTitleChunker_Registered(t *testing.T) {
	factory, cat, meta, ok := runtime.DefaultRegistry.Lookup("HierarchyTitleChunker")
	if !ok {
		t.Fatal("HierarchyTitleChunker: registry miss")
	}
	if cat != runtime.CategoryIngestion {
		t.Errorf("category = %q, want %q", cat, runtime.CategoryIngestion)
	}
	if factory == nil {
		t.Error("factory is nil")
	}
	if len(meta.Inputs) == 0 {
		t.Errorf("inputs metadata is empty")
	}
	if len(meta.Outputs) == 0 {
		t.Errorf("outputs metadata is empty")
	}
}

func TestHierarchyTitleChunker_InputsOutputs_NonEmpty(t *testing.T) {
	_, _, meta, ok := runtime.DefaultRegistry.Lookup("HierarchyTitleChunker")
	if !ok {
		t.Fatal("registry miss")
	}
	if len(meta.Inputs) == 0 {
		t.Error("inputs metadata is empty")
	}
	if len(meta.Outputs) == 0 {
		t.Error("outputs metadata is empty")
	}
}

func TestHierarchyTitleChunker_NewRejectsMissingHierarchy(t *testing.T) {
	if _, err := NewHierarchyTitleChunker(map[string]any{
		"levels": [][]string{{`^# `}},
	}); err == nil {
		t.Fatal("expected error for missing hierarchy, got nil")
	}
}

func TestHierarchyTitleChunker_NewRejectsBadHierarchy(t *testing.T) {
	if _, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 0,
		"levels":    [][]string{{`^# `}},
	}); err == nil {
		t.Fatal("expected error for hierarchy=0, got nil")
	}
}

func TestHierarchyTitleChunker_InvokeEmptyInput(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 1,
		"levels":    [][]string{{`^# `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 0 {
		t.Errorf("chunks = %d, want 0", len(chunks))
	}
}

func TestHierarchyTitleChunker_NestedHeadings(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy":               2,
		"levels":                  [][]string{{`^# `}, {`^## `}, {`^### `}},
		"include_heading_content": true,
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	input := "# H1\nbody1a\nbody1b\n## H2a\nbody2a1\nbody2a2\n## H2b\nbody2b1\n# H1-2\nbody-last"
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name": "doc.md",
		"json": []map[string]any{{"text": input, "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	for i, ck := range chunks {
		if text, _ := ck["text"].(string); text == "" {
			t.Errorf("chunk[%d] text is empty", i)
		}
	}
}

func TestHierarchyTitleChunker_LeafOnlyDefault(t *testing.T) {
	// include_heading_content = false (default): every emitted
	// chunk path should be a leaf-only path (no body content under
	// non-leaf headings surfaces).
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^# `}, {`^## `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	_, err = c.Invoke(t.Context(), nil, map[string]any{
		"name": "doc.md",
		"json": []map[string]any{{"text": "# A\nbody a\n## A1\nbody a1\n# B\nbody b", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
}

// TestHierarchyChunker_StructuredMetadata pins Gap E for the hierarchy
// strategy: a structured (output_format=chunks) image record keeps its
// doc_type_kwd and img_id on the emitted chunk.
func TestHierarchyChunker_StructuredMetadata(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 1,
		"levels":    [][]string{{`^# `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "# H1", "doc_type_kwd": "text"},
		{"text": "body one", "doc_type_kwd": "text"},
		{"text": "imgA caption", "doc_type_kwd": "image", "img_id": "a"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":          "doc",
		"output_format": "chunks",
		"chunks":        items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	found := false
	for _, ck := range chunks {
		if dt, _ := ck["doc_type_kwd"].(string); dt == "image" {
			found = true
			if ck["img_id"] != "a" {
				t.Errorf("image chunk img_id = %v, want a", ck["img_id"])
			}
		}
	}
	if !found {
		t.Fatal("no image chunk emitted")
	}
}

func TestHierarchyTitleChunker_InvokeDeterministic(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^# `}, {`^## `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	inputs := map[string]any{
		"name": "doc.md",
		"json": []map[string]any{{"text": "# A\nbody a\n## A1\nbody a1\n## A2\nbody a2\n# B\nbody b", "doc_type_kwd": "text"}},
	}
	var firstLen int
	var firstTexts []string
	for run := 0; run < 10; run++ {
		out, err := c.Invoke(t.Context(), nil, inputs)
		if err != nil {
			t.Fatalf("Invoke run %d: %v", run, err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		texts := make([]string, len(chunks))
		for i, ck := range chunks {
			texts[i], _ = ck["text"].(string)
		}
		if run == 0 {
			firstLen = len(chunks)
			firstTexts = texts
			continue
		}
		if firstLen != len(chunks) {
			t.Fatalf("run %d: chunk count changed (%d vs %d)", run, len(chunks), firstLen)
		}
		for i := range chunks {
			if firstTexts[i] != texts[i] {
				t.Fatalf("run %d: chunk[%d] text changed", run, i)
			}
		}
	}
}

// TestHierarchyTitleChunker_ConsecutiveNonTextOrder pins Gap G: two
// consecutive non-text records must stay in input order and ahead of
// the following text run. Python's flush_text_records flushes the
// preceding text run on the first non-text and is a no-op for the next
// non-text, yielding [..., N1, N2, run, ...]; the old loop flushed the
// trailing run early, yielding [..., N1, run, N2].
// TestHierarchyTitleChunker_ColonTitlePromotion verifies that a line
// ending with colon, having sentence-ending punctuation before it, and
// at least 32 chars between them, is promoted to heading level (mirroring
// Python make_colon_as_title intent). Two colon headings produce 2 chunks
// while without the fix all text would merge into 1 chunk.
func TestHierarchyTitleChunker_ColonTitlePromotion(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^# `}}, // won't match our plain text
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "Introductory section providing background. The scope and purpose of this document are defined as follows:", "doc_type_kwd": "text"},
		{"text": "Body one.", "doc_type_kwd": "text"},
		{"text": "Another section continuing the discussion. The key provisions are outlined below:", "doc_type_kwd": "text"},
		{"text": "Body two.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "test.txt",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	// Without fix: 1 chunk (all body). With fix: 2 chunks (colon heading + body each).
	if len(chunks) != 2 {
		t.Fatalf("len(chunks) = %d, want 2 (colon titles should each produce a chunk)", len(chunks))
	}
}

// TestHierarchyTitleChunker_ColonTitleShortLine_Negative verifies that
// short colon-ended lines (e.g. "Note:") are NOT promoted, avoiding
// false positives.
func TestHierarchyTitleChunker_ColonTitleShortLine_Negative(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^# `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "Note:", "doc_type_kwd": "text"},
		{"text": "Body text.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "test.txt",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	// Short colon line must NOT be promoted: all body → 1 chunk.
	if len(chunks) != 1 {
		t.Fatalf("len(chunks) = %d, want 1 (short colon line must not be promoted)", len(chunks))
	}
}

// TestHierarchyTitleChunker_ShortNumericLineFilter verifies that
// purely numeric short lines are filtered to body level even when
// they match a heading regex (mirroring Python tree_merge's
// line filter: len(t.split("@")[0].strip()) > 1 + not purely numeric).
func TestHierarchyTitleChunker_ShortNumericLineFilter(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^[0-9]+$`}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "1", "doc_type_kwd": "text"},
		{"text": "Introduction paragraph.", "doc_type_kwd": "text"},
		{"text": "2", "doc_type_kwd": "text"},
		{"text": "Methodology paragraph.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "test.txt",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	// Without fix: "1" and "2" match ^[0-9]+$ → 2 chunks
	// With fix: "1" and "2" are purely numeric → filtered to body → 1 chunk
	if len(chunks) != 1 {
		t.Fatalf("len(chunks) = %d, want 1 (purely numeric lines filtered to body)", len(chunks))
	}
}

// TestIsColonTitle_CJKEdgeCase verifies the isColonTitle function with
// CJK sentence-ending punctuation (。). When there are exactly 31 ASCII
// characters between the 。 and the ：, the function must return false
// (31 < 32 rune threshold). The Go byte-offset bug (body[lastPunct+1:])
// would corrupt the CJK punctuation bytes and artifactually inflate the
// rune count past 32, causing a false positive.
func TestIsColonTitle_CJKEdgeCase(t *testing.T) {
	// 31 ASCII chars between 。 and ： → < 32 runes → must not promote
	line := "abc。1234567890123456789012345678901："
	if isColonTitle(line) {
		t.Error("isColonTitle should be false: 31 ASCII chars between CJK punct and colon is < 32")
	}

	// 32 ASCII chars → exactly 32 → must promote
	line32 := "abc。12345678901234567890123456789012："
	if !isColonTitle(line32) {
		t.Error("isColonTitle should be true: 32 ASCII chars between CJK punct and colon is >= 32")
	}
}

// TestIsColonTitle_ASCII_NoRegression verifies the existing ASCII-only
// isColonTitle path still works correctly (regression guard).
func TestIsColonTitle_ASCII_NoRegression(t *testing.T) {
	// 32 ASCII chars between . and : → must promote
	line := "abc.12345678901234567890123456789012:"
	if !isColonTitle(line) {
		t.Error("isColonTitle should be true: 32 ASCII chars between . and :")
	}
	// 31 ASCII chars → must NOT promote
	line31 := "abc.1234567890123456789012345678901:"
	if isColonTitle(line31) {
		t.Error("isColonTitle should be false: 31 ASCII chars between . and :")
	}
	// Short colon line → must NOT promote
	if isColonTitle("Note:") {
		t.Error("isColonTitle should be false for short colon line")
	}
}

// TestHierarchyTitleChunker_ColonTitlePromotion_CJK_EdgeCase verifies
// the CJK colon-title edge case through the full hierarchy chunker
// pipeline. With 31 ASCII chars between 。 and ： the line must NOT be
// promoted (1 chunk), but the byte-offset bug causes a false promotion
// (2 chunks).
func TestHierarchyTitleChunker_ColonTitlePromotion_CJK_EdgeCase(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^# `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "abc。1234567890123456789012345678901：", "doc_type_kwd": "text"},
		{"text": "Body one.", "doc_type_kwd": "text"},
		{"text": "def。1234567890123456789012345678901：", "doc_type_kwd": "text"},
		{"text": "Body two.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "test.txt",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	// With fix: both have 31 < 32 → NOT promoted → 1 chunk (all body).
	// Without fix: byte-offset corruption inflates rune count past 32 → both promoted → 2 chunks.
	if len(chunks) != 1 {
		t.Fatalf("len(chunks) = %d, want 1 (31 ASCII chars between CJK punct and colon is < 32, must NOT promote)", len(chunks))
	}
}

// TestHierarchyTitleChunker_ShortSingleCJKLineFilter verifies that a
// single CJK character (3 bytes UTF-8) is filtered to body level.
// The Go byte-count bug (len(text) <= 1) would let it through because
// len("案") = 3 > 1, but Python's Unicode-aware len returns 1, so the
// line should be filtered to body. Without the fix the single CJK char
// would be promoted when it matches a heading regex.
func TestHierarchyTitleChunker_ShortSingleCJKLineFilter(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^..?$`}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "案", "doc_type_kwd": "text"},
		{"text": "Body one.", "doc_type_kwd": "text"},
		{"text": "例", "doc_type_kwd": "text"},
		{"text": "Body two.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "test.txt",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	// With fix: "案" is 1 rune → len <= 1 → filtered to body → 1 chunk.
	// Without fix: len("案") = 3 bytes > 1 → passes filter → ^..?$ matches → 2 chunks.
	if len(chunks) != 1 {
		t.Fatalf("len(chunks) = %d, want 1 (single CJK char must be filtered to body)", len(chunks))
	}
}

// TestHierarchyTitleChunker_LayoutHeadingFallback verifies that
// records with layout "heading" (from office_oxide DOCX parsing)
// are treated as heading nodes in the tree, even when their text
// doesn't match any regex pattern. Without the fix, such records
// are treated as body text — all content merges into one chunk.
func TestHierarchyTitleChunker_LayoutHeadingFallback(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 2,
		"levels":    [][]string{{`^# `}, {`^## `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "Introduction", "doc_type_kwd": "text", "layout": "heading"},
		{"text": "Intro body.", "doc_type_kwd": "text"},
		{"text": "Background", "doc_type_kwd": "text", "layout": "heading"},
		{"text": "Background body.", "doc_type_kwd": "text"},
		{"text": "Conclusion", "doc_type_kwd": "text", "layout": "heading"},
		{"text": "Final words.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "test.docx",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) == 0 {
		t.Fatal("chunks: want >=1, got 0")
	}
	// Without the fix: 1 chunk (all text merged as body under root).
	// With the fix: 3 chunks (one per heading + its body).
	if len(chunks) != 3 {
		t.Fatalf("len(chunks) = %d, want 3 (3 layout=headings should produce 3 chunks)", len(chunks))
	}
	for _, ck := range chunks {
		text, _ := ck["text"].(string)
		if text == "" {
			t.Error("chunk text is empty")
		}
	}
}

// TestHierarchyTitleChunker_ConsecutiveNonTextOrder pins Gap G: two
func TestHierarchyTitleChunker_ConsecutiveNonTextOrder(t *testing.T) {
	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy": 1,
		"levels":    [][]string{{`^# `}},
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	items := []map[string]any{
		{"text": "# H1", "doc_type_kwd": "text"},
		{"text": "body one", "doc_type_kwd": "text"},
		{"text": "imgA caption", "doc_type_kwd": "image", "img_id": "a"},
		{"text": "imgB caption", "doc_type_kwd": "image", "img_id": "b"},
		{"text": "# H2", "doc_type_kwd": "text"},
		{"text": "body two", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "doc",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	idx := func(sub string) int {
		for i, ck := range chunks {
			if text, _ := ck["text"].(string); strings.Contains(text, sub) {
				return i
			}
		}
		return -1
	}
	iA := idx("imgA caption")
	iB := idx("imgB caption")
	iBody := idx("body two")
	if iA < 0 || iB < 0 || iBody < 0 {
		t.Fatalf("missing expected chunks: imgA=%d imgB=%d body=%d (chunks=%d)", iA, iB, iBody, len(chunks))
	}
	if !(iA < iB && iB < iBody) {
		t.Errorf("non-text order wrong: imgA=%d imgB=%d body=%d, want imgA<imgB<body", iA, iB, iBody)
	}
}

// hierarchyChunkTexts runs TitleChunker (method=hierarchy) over structured
// items and returns the emitted chunk texts in order.
func hierarchyChunkTexts(t *testing.T, params map[string]any, items []map[string]any) []string {
	t.Helper()
	conf := map[string]any{"method": "hierarchy"}
	maps.Copy(conf, params)
	c, err := NewTitleChunker(conf)
	if err != nil {
		t.Fatalf("NewTitleChunker: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":   "doc",
		"chunks": items,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := out["chunks"].([]map[string]any)
	texts := make([]string, len(chunks))
	for i, ck := range chunks {
		texts[i], _ = ck["text"].(string)
	}
	return texts
}

func textItem(text string) map[string]any {
	return map[string]any{"text": text, "doc_type_kwd": "text"}
}

func imageItem(text string) map[string]any {
	return map[string]any{"text": text, "doc_type_kwd": "image", "img_id": text}
}

// TestHierarchyTitleChunker_HeadingPathSurvivesMedia pins issue #18293:
// body text that follows an image/table under the same heading keeps
// its ancestor heading path, and headings carried over the media are
// not re-emitted as heading-only chunks.
func TestHierarchyTitleChunker_HeadingPathSurvivesMedia(t *testing.T) {
	cases := []struct {
		name           string
		hierarchy      int
		includeHeading bool
		items          []map[string]any
		want           []string
	}{
		{
			name:           "single level",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter 1"),
				textItem("before figure"),
				imageItem("figure"),
				textItem("after figure"),
			},
			want: []string{
				"# Chapter 1\nbefore figure\n",
				"figure",
				"# Chapter 1\nafter figure\n",
			},
		},
		{
			name:           "nested ancestors and following sibling",
			hierarchy:      2,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter 1"),
				textItem("## 1.1 Background"),
				textItem("before figure"),
				imageItem("figure"),
				textItem("after figure"),
				textItem("## 1.2 Goals"),
				textItem("goals body"),
			},
			want: []string{
				"# Chapter 1\n## 1.1 Background\nbefore figure\n",
				"figure",
				"# Chapter 1\n## 1.1 Background\nafter figure\n",
				"# Chapter 1\n## 1.2 Goals\ngoals body\n",
			},
		},
		{
			name:           "leaf-only paths without include_heading_content",
			hierarchy:      2,
			includeHeading: false,
			items: []map[string]any{
				textItem("# Chapter 1"),
				textItem("chapter intro"),
				textItem("## 1.1 Background"),
				textItem("before figure"),
				imageItem("figure"),
				textItem("after figure"),
			},
			want: []string{
				"# Chapter 1\nchapter intro\n## 1.1 Background\nbefore figure\n",
				"figure",
				"# Chapter 1\n## 1.1 Background\nafter figure\n",
			},
		},
		{
			name:           "consecutive media emit no heading-only chunk",
			hierarchy:      2,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter 1"),
				textItem("## 1.1 Background"),
				textItem("before figures"),
				imageItem("figure A"),
				imageItem("figure B"),
				textItem("after figures"),
			},
			want: []string{
				"# Chapter 1\n## 1.1 Background\nbefore figures\n",
				"figure A",
				"figure B",
				"# Chapter 1\n## 1.1 Background\nafter figures\n",
			},
		},
		{
			name:           "media before the first heading",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				imageItem("cover"),
				textItem("# Chapter 1"),
				textItem("body"),
			},
			want: []string{
				"cover",
				"# Chapter 1\nbody\n",
			},
		},
		{
			name:           "media directly after a heading",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter 1"),
				imageItem("figure"),
				textItem("after figure"),
			},
			want: []string{
				"# Chapter 1\n",
				"figure",
				"# Chapter 1\nafter figure\n",
			},
		},
		{
			name:           "new top-level heading after media",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter 1"),
				textItem("body one"),
				imageItem("figure"),
				textItem("# Chapter 2"),
				textItem("body two"),
			},
			want: []string{
				"# Chapter 1\nbody one\n",
				"figure",
				"# Chapter 2\nbody two\n",
			},
		},
		{
			// Only the open heading chain is carried over: 1.1 is
			// closed by 1.2 before the figure and must not reappear.
			name:           "closed sibling heading is not carried",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter 1"),
				textItem("## 1.1 Background"),
				textItem("background body"),
				textItem("## 1.2 Goals"),
				textItem("goals body"),
				imageItem("figure"),
				textItem("after figure"),
			},
			want: []string{
				"# Chapter 1\n## 1.1 Background\nbackground body\n## 1.2 Goals\ngoals body\n",
				"figure",
				"# Chapter 1\n## 1.2 Goals\nafter figure\n",
			},
		},
		{
			// The post-media run keeps its own section boundaries: the
			// carried chapter is context for each new section and does
			// not pull them under one chunk, and the closed Background
			// heading is not carried into them.
			name:           "shallow hierarchy keeps sibling sections after media",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter"),
				textItem("## Background"),
				textItem("background body"),
				imageItem("figure"),
				textItem("## Goals"),
				textItem("goals body"),
				textItem("## Results"),
				textItem("results body"),
			},
			want: []string{
				"# Chapter\n## Background\nbackground body\n",
				"figure",
				"# Chapter\n## Goals\ngoals body\n",
				"# Chapter\n## Results\nresults body\n",
			},
		},
		{
			// At depth 1, ## Goals is body of the run's root group, as it
			// would be without the image: it closes the carried Background
			// but does not split the group.
			name:           "heading closing a carried heading keeps the group",
			hierarchy:      1,
			includeHeading: true,
			items: []map[string]any{
				textItem("# Chapter"),
				textItem("## Background"),
				textItem("intro"),
				imageItem("figure"),
				textItem("continuation"),
				textItem("## Goals"),
				textItem("goals body"),
				textItem("# Next chapter"),
				textItem("next body"),
			},
			want: []string{
				"# Chapter\n## Background\nintro\n",
				"figure",
				"# Chapter\n## Background\ncontinuation\n## Goals\ngoals body\n",
				"# Next chapter\nnext body\n",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hierarchyChunkTexts(t, map[string]any{
				"hierarchy":               tc.hierarchy,
				"levels":                  [][]string{{`^# `, `^## `}},
				"include_heading_content": tc.includeHeading,
			}, tc.items)
			if !slices.Equal(got, tc.want) {
				t.Errorf("chunks mismatch\ngot:  %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestTitleChunker_PreservesAssertedHeadingLevels(t *testing.T) {
	items := []map[string]any{
		{"text": "Architecture", "doc_type_kwd": "text", "layout": "heading", "heading_level": 1},
		{"text": "Storage", "doc_type_kwd": "text", "layout": "heading", "heading_level": 2},
		{"text": "WAL", "doc_type_kwd": "text", "layout": "heading", "heading_level": 3},
		{"text": "WAL details.", "doc_type_kwd": "text"},
		{"text": "Query", "doc_type_kwd": "text", "layout": "heading", "heading_level": 2},
		{"text": "Query details.", "doc_type_kwd": "text"},
		{"text": "Operations", "doc_type_kwd": "text", "layout": "heading", "heading_level": 1},
		{"text": "Ops details.", "doc_type_kwd": "text"},
	}

	t.Run("hierarchy=1 merges subheadings under level-1 headings", func(t *testing.T) {
		got := hierarchyChunkTexts(t, map[string]any{
			"hierarchy": 1,
			"levels":    [][]string{{`^# `, `^## `}},
		}, items)
		want := []string{
			"Architecture\nStorage\nWAL\nWAL details.\nQuery\nQuery details.\n",
			"Operations\nOps details.\n",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("hierarchy=1 chunks mismatch\ngot:  %q\nwant: %q", got, want)
		}
	})

	t.Run("hierarchy=2 splits at level-2 and carries level-1 ancestor", func(t *testing.T) {
		got := hierarchyChunkTexts(t, map[string]any{
			"hierarchy": 2,
			"levels":    [][]string{{`^# `, `^## `}},
		}, items)
		want := []string{
			"Architecture\nStorage\nWAL\nWAL details.\n",
			"Architecture\nQuery\nQuery details.\n",
			"Operations\nOps details.\n",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("hierarchy=2 chunks mismatch\ngot:  %q\nwant: %q", got, want)
		}
	})

	t.Run("group chunker respects native heading depth", func(t *testing.T) {
		longBody := strings.Repeat("detailed section documentation content ", 12)
		longItems := []map[string]any{
			{"text": "Architecture", "doc_type_kwd": "text", "layout": "heading", "heading_level": 1},
			{"text": "Storage", "doc_type_kwd": "text", "layout": "heading", "heading_level": 2},
			{"text": longBody, "doc_type_kwd": "text"},
			{"text": "Query", "doc_type_kwd": "text", "layout": "heading", "heading_level": 2},
			{"text": longBody, "doc_type_kwd": "text"},
			{"text": "Operations", "doc_type_kwd": "text", "layout": "heading", "heading_level": 1},
			{"text": longBody, "doc_type_kwd": "text"},
		}
		c, err := NewGroupTitleChunker(map[string]any{
			"hierarchy": 1,
			"levels":    [][]string{{`^# `, `^## `}},
		})
		if err != nil {
			t.Fatalf("NewGroupTitleChunker: %v", err)
		}
		out, err := c.Invoke(t.Context(), nil, map[string]any{
			"name":   "spec.docx",
			"chunks": longItems,
		})
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		if len(chunks) != 2 {
			t.Fatalf("got %d chunks, want 2 (Architecture with Storage+Query, then Operations): %#v", len(chunks), chunks)
		}
		if got := toString(chunks[0]["text"]); !strings.Contains(got, "Architecture\nStorage\n") || !strings.Contains(got, "\nQuery\n") {
			t.Fatalf("chunk[0] did not keep level-2 headings under Architecture: %q", got)
		}
		if got := toString(chunks[1]["text"]); !strings.HasPrefix(got, "Operations\n") {
			t.Fatalf("chunk[1] = %q, want Operations section", got)
		}
	})
}

func TestResolveTitleLevels_AssertedHeadingLevelPrecedenceAndValidation(t *testing.T) {
	p := &titleChunkerParam{}
	p.Update(map[string]any{
		"levels":    [][]string{{`^Chapter `, `^Section `}},
		"hierarchy": 2,
	})

	records := []lineRecord{
		{text: "Chapter 1", docType: "text", layout: "heading", fields: map[string]any{"heading_level": 1}},
		{text: "Section 1", docType: "text", layout: "heading", fields: map[string]any{"heading_level": 2}},
		{text: "Appendix", docType: "text", layout: "heading", fields: map[string]any{"heading_level": float64(1)}},
		{text: "Appendix Notes", docType: "text", layout: "heading", fields: map[string]any{"heading_level": float64(2)}},
		{text: "Legacy Heading", docType: "text", layout: "heading"},
		{text: "Zero Level", docType: "text", layout: "heading", fields: map[string]any{"heading_level": 0}},
		{text: "Fractional Level", docType: "text", layout: "heading", fields: map[string]any{"heading_level": 1.5}},
		{text: "String Level", docType: "text", layout: "heading", fields: map[string]any{"heading_level": "two"}},
		{text: "Body line", docType: "text"},
	}

	got := resolveTitleLevels(records, p)
	want := []int{1, 2, 3, 4, 3, 3, 3, 3, bodyLevel}
	if !slices.Equal(got, want) {
		t.Fatalf("levels = %v, want %v", got, want)
	}
}
