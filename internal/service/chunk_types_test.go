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
	"reflect"
	"testing"

	"ragflow/internal/common"
)

func TestNewSourcedChunks_Empty(t *testing.T) {
	result := NewSourcedChunks(nil)
	if len(result) != 0 {
		t.Errorf("expected empty, got %d", len(result))
	}
	result = NewSourcedChunks([]map[string]interface{}{})
	if len(result) != 0 {
		t.Errorf("expected empty, got %d", len(result))
	}
}

func TestNewSourcedChunks_NilEntry(t *testing.T) {
	result := NewSourcedChunks([]map[string]interface{}{nil, {"id": "c1"}})
	if len(result) != 1 {
		t.Errorf("expected 1 (nil skipped), got %d", len(result))
	}
}

func TestNewSourcedChunks_PrimaryKeys(t *testing.T) {
	raw := []map[string]interface{}{{
		"chunk_id":            "abc",
		"content_with_weight": "hello world",
		"doc_id":              "doc1",
		"docnm_kwd":           "My Doc",
		"kb_id":               "kb1",
		"image_id":            "img1",
		"positions":           "1-10",
		"url":                 "http://example.com",
		"similarity":          0.95,
		"vector_similarity":   0.87,
		"term_similarity":     0.03,
		"doc_type_kwd":        "pdf",
		"document_metadata":   map[string]interface{}{"author": "test"},
	}}
	result := NewSourcedChunks(raw)
	if len(result) != 1 {
		t.Fatalf("expected 1, got %d", len(result))
	}
	r := result[0]
	if r.ID != "abc" {
		t.Errorf("ID = %q, want abc", r.ID)
	}
	if r.Content != "hello world" {
		t.Errorf("Content = %q", r.Content)
	}
	if r.DocName != "My Doc" {
		t.Errorf("DocName = %q", r.DocName)
	}
	if r.Similarity != 0.95 {
		t.Errorf("Similarity = %f", r.Similarity)
	}
	if r.DocumentMetadata == nil {
		t.Error("DocumentMetadata should not be nil")
	}
}

func TestNewSourcedChunks_FallbackKeys(t *testing.T) {
	raw := []map[string]interface{}{{
		"id":            "fallback-id",
		"content":       "fallback content",
		"document_id":   "fallback-doc",
		"document_name": "fallback-name",
		"dataset_id":    "fallback-kb",
		"img_id":        "fallback-img",
		"position_int":  "11-20",
		"doc_type":      "markdown",
	}}
	result := NewSourcedChunks(raw)
	r := result[0]
	if r.ID != "fallback-id" {
		t.Errorf("ID = %q", r.ID)
	}
	if r.Content != "fallback content" {
		t.Errorf("Content = %q", r.Content)
	}
	if r.DocType != "markdown" {
		t.Errorf("DocType = %q", r.DocType)
	}
}

func TestNewSourcedChunks_EmptyStringSkipped(t *testing.T) {
	raw := []map[string]interface{}{{
		"chunk_id":            "",
		"id":                  "",
		"content_with_weight": "",
	}}
	result := NewSourcedChunks(raw)
	r := result[0]
	if r.ID != "" {
		t.Errorf("expected empty ID for empty primary+fallback, got %q", r.ID)
	}
}

func TestChunksFormat_Empty(t *testing.T) {
	if got := ChunksFormat(nil); len(got) != 0 {
		t.Errorf("expected empty for nil, got %d", len(got))
	}
	if got := ChunksFormat([]SourcedChunk{}); len(got) != 0 {
		t.Errorf("expected empty for empty slice, got %d", len(got))
	}
}

func TestChunksFormat_Positions(t *testing.T) {
	coords := [][]float64{{2, 0, 0, 0, 0}}
	pages := [][]int{{1, 10, 20, 30, 40}, {2, 11, 21, 31, 41}}
	rows := [][]int64{{4, 10, 20, 30, 40}}
	decoded := []any{[]any{3.0, 1.5, 2.5, 4.0, 5.0}}
	for _, tt := range []struct {
		name string
		raw  map[string]any
		want any
	}{
		{"positions", map[string]any{"positions": coords}, coords},
		{"position_int", map[string]any{"position_int": coords}, coords},
		{"primary wins", map[string]any{"positions": decoded, "position_int": "1-10"}, decoded},
		{"multiple pages", map[string]any{"position_int": pages}, pages},
		{"string", map[string]any{"positions": "1-10"}, "1-10"},
		{"empty primary", map[string]any{"positions": "", "position_int": "11-20"}, "11-20"},
		{"nil primary", map[string]any{"positions": nil, "position_int": coords}, coords},
		{"nil slice", map[string]any{"positions": [][]int(nil), "position_int": rows}, rows},
		{"empty coordinates", map[string]any{"positions": []any{}}, ""},
		{"wrong type", map[string]any{"positions": 2}, ""},
		{"binary data", map[string]any{"positions": []byte("bad"), "position_int": coords}, coords},
		{"missing", map[string]any{}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := ChunksFormat(NewSourcedChunks([]map[string]any{tt.raw}))[0]["positions"]
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("positions = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestChunksFormat_FieldMapping(t *testing.T) {
	ck := SourcedChunk{
		ID:               "abc",
		Content:          "hello world",
		DocID:            "doc1",
		DocName:          "My Doc",
		DatasetID:        "kb1",
		ImageID:          "img1",
		Positions:        "1-10",
		URL:              "http://x.com",
		Similarity:       0.95,
		VectorSimilarity: 0.87,
		TermSimilarity:   0.03,
		DocType:          "pdf",
		DocumentMetadata: map[string]interface{}{"author": "test"},
	}
	result := ChunksFormat([]SourcedChunk{ck})
	if len(result) != 1 {
		t.Fatalf("expected 1, got %d", len(result))
	}
	r := result[0]
	if r["id"] != "abc" {
		t.Errorf("id = %v", r["id"])
	}
	if r["content"] != "hello world" {
		t.Errorf("content = %v", r["content"])
	}
	if r["document_name"] != "My Doc" {
		t.Errorf("document_name = %v", r["document_name"])
	}
	if r["row_id"] != "abc" {
		t.Errorf("row_id = %v", r["row_id"])
	}
}

func TestGetMap_NilAndMissing(t *testing.T) {
	if getMap(nil, "x") != nil {
		t.Error("nil map should return nil")
	}
	if getMap(map[string]interface{}{}, "x") != nil {
		t.Error("missing key should return nil")
	}
	if getMap(map[string]interface{}{"x": "not a map"}, "x") != nil {
		t.Error("wrong type should return nil")
	}
}

func TestGetStr_MultipleKeys(t *testing.T) {
	m := map[string]interface{}{"b": "value"}
	if getStr(m, "a", "b") != "value" {
		t.Error("should prefer primary, fall back to secondary")
	}
	if getStr(m, "x", "y") != "" {
		t.Error("should return empty for missing keys")
	}
	emptyMap := map[string]interface{}{"e": ""}
	if getStr(emptyMap, "e") != "" {
		t.Error("should return empty for empty string")
	}
}

func TestGetFloat_Types(t *testing.T) {
	m := map[string]interface{}{
		"f64": float64(3.14),
		"f32": float32(1.5),
		"i":   42,
		"i64": int64(100),
	}
	if getFloat(m, "f64") != 3.14 {
		t.Error("float64 failed")
	}
	if getFloat(m, "f32") != 1.5 {
		t.Error("float32 failed")
	}
	if getFloat(m, "i") != 42 {
		t.Error("int failed")
	}
	if getFloat(m, "i64") != 100 {
		t.Error("int64 failed")
	}
	if getFloat(m, "missing") != 0 {
		t.Error("missing should return 0")
	}
}

func TestSourcedChunk_ZeroValue(t *testing.T) {
	var ck SourcedChunk
	if got := ChunksFormat([]SourcedChunk{ck})[0]["positions"]; got != "" {
		t.Errorf("zero SourcedChunk positions = %#v, want empty string", got)
	}
	if ck.ID != "" {
		t.Error("zero SourcedChunk should have empty ID")
	}
	if ck.Similarity != 0 {
		t.Error("zero SourcedChunk should have zero Similarity")
	}
	if ck.DocumentMetadata != nil {
		t.Error("zero SourcedChunk should have nil DocumentMetadata")
	}
}

func TestNewSourcedChunks_RoundTrip(t *testing.T) {
	original := []SourcedChunk{{
		ID:               "id1",
		Content:          "content1",
		DocID:            "doc1",
		DocName:          "doc name",
		DatasetID:        "kb1",
		ImageID:          "img1",
		Positions:        "1-5",
		URL:              "http://x",
		Similarity:       0.9,
		VectorSimilarity: 0.8,
		TermSimilarity:   0.1,
		DocType:          "pdf",
		DocumentMetadata: map[string]interface{}{"k": "v"},
	}}
	formatted := ChunksFormat(original)
	roundTripped := NewSourcedChunks(formatted)
	if len(roundTripped) != len(original) {
		t.Fatalf("round trip length mismatch: %d vs %d", len(roundTripped), len(original))
	}
	r := roundTripped[0]
	if r.ID != original[0].ID {
		t.Error("ID mismatch after round trip")
	}
	if r.Content != original[0].Content {
		t.Error("Content mismatch after round trip")
	}
	if r.DocName != original[0].DocName {
		t.Error("DocName mismatch after round trip")
	}
}

func TestGetPageNum_Nil(t *testing.T) {
	if got := common.CoalesceInt(nil, 10); got != 10 {
		t.Errorf("CoalesceInt(nil, 10) = %d, want 10", got)
	}
}

func TestGetPageNum_ZeroReturnsDefault(t *testing.T) {
	val := 0
	if got := common.CoalesceInt(&val, 5); got != 5 {
		t.Errorf("CoalesceInt(&0, 5) = %d, want 5", got)
	}
}

func TestGetPageNum_NegativeReturnsDefault(t *testing.T) {
	val := -1
	if got := common.CoalesceInt(&val, 5); got != 5 {
		t.Errorf("CoalesceInt(&-1, 5) = %d, want 5", got)
	}
}

func TestGetPageNum_Valid(t *testing.T) {
	val := 3
	if got := common.CoalesceInt(&val, 5); got != 3 {
		t.Errorf("CoalesceInt(&3, 5) = %d, want 3", got)
	}
}

func TestGetPageSize_Nil(t *testing.T) {
	if got := common.CoalesceInt(nil, 20); got != 20 {
		t.Errorf("CoalesceInt(nil, 20) = %d, want 20", got)
	}
}

func TestGetPageSize_ZeroReturnsDefault(t *testing.T) {
	val := 0
	if got := common.CoalesceInt(&val, 20); got != 20 {
		t.Errorf("CoalesceInt(&0, 20) = %d, want 20", got)
	}
}

func TestGetPageSize_Valid(t *testing.T) {
	val := 50
	if got := common.CoalesceInt(&val, 20); got != 50 {
		t.Errorf("CoalesceInt(&50, 20) = %d, want 50", got)
	}
}

func TestGetFloat(t *testing.T) {
	tests := []struct {
		name string
		m    map[string]interface{}
		key  string
		want float64
	}{
		{"present", map[string]interface{}{"score": 3.5}, "score", 3.5},
		{"missing", map[string]interface{}{}, "score", 0},
		{"wrong type", map[string]interface{}{"score": "3.5"}, "score", 0},
		{"nil value", map[string]interface{}{"score": nil}, "score", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getFloat(tt.m, tt.key); got != tt.want {
				t.Errorf("getFloat() = %v, want %v", got, tt.want)
			}
		})
	}
}

// sha256ChunkID is the 64-digit id compiled rows carry; the list hides them, so it
// is not a prefix the box accepts.
const sha256ChunkID = "015efa9ef476afb0e46aadd2c25b8d41195a377faeb306824f3dda64797de19a"

// A chunk id is 16 hex digits, so a leading part of one is a legitimate search term.
func TestIsChunkIDPrefix(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"0123456789abcdef", true},
		{"0123456789ABCDEF", true},
		{"0123", true},
		{"a", true},
		{sha256ChunkID, false},
		{sha256ChunkID[:16], true},
		{"", false},
		{"   ", false},
		{"0123456789abcde", true},
		{"xyz", false},
		{"0123 4567", false},
		{"0123-4567", false},
	}
	for _, tt := range tests {
		if got := IsChunkIDPrefix(tt.value); got != tt.want {
			t.Errorf("IsChunkIDPrefix(%q) = %v, want %v", tt.value, got, tt.want)
		}
	}
}

// The normalizer lowercases (ids are stored lowercase) and trims the one prefix.
func TestNormalizeChunkIDPrefix(t *testing.T) {
	tests := []struct{ raw, want string }{
		{" 0123 ", "0123"},
		{"ABCD", "abcd"},
		{"0123456789ABCDEF", "0123456789abcdef"},
		{sha256ChunkID, ""},
		{"0123 4567", ""},
		{"0123,4567", ""},
		{"zz", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := NormalizeChunkIDPrefix(tt.raw); got != tt.want {
			t.Errorf("NormalizeChunkIDPrefix(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
