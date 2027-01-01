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

// Package esostest shares write-contract tests for Elasticsearch and OpenSearch.
package esostest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type chunkStore interface {
	GetFields([]map[string]any, []string) map[string]map[string]any
	InsertChunks(context.Context, []map[string]any, string, string, string) ([]string, error)
}

// AssertStoredField checks a JSON-decoded field. Numbers decode as float64
// and arrays as []any.
func AssertStoredField(t *testing.T, doc map[string]any, key string, want any) {
	t.Helper()
	got, ok := doc[key]
	if !ok {
		t.Errorf("stored doc missing field %q", key)
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("field %q = %#v, want %#v", key, got, want)
	}
}

// CheckInsertChunksWritesIngestionShape verifies that the bulk request preserves
// the index field names emitted by indexdoc.ProcessChunksForPipeline.
func CheckInsertChunksWritesIngestionShape[E chunkStore, R any](t *testing.T, newEngine func(*testing.T, string) E, bulkHeaders http.Header, convert func(*R, string) []map[string]any) {
	t.Helper()
	var bulkBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "_mapping") {
			t.Errorf("write requested mapping %s", r.URL.Path)
		}
		if r.URL.Path != "/_bulk" {
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read bulk body: %v", err)
			return
		}
		bulkBody = body
		maps.Copy(w.Header(), bulkHeaders)
		_, _ = w.Write([]byte(`{"errors":false,"items":[]}`))
	}))
	defer srv.Close()
	engine := newEngine(t, srv.URL)

	// Use a different input kb_id to exercise the datasetID override.
	vec := []float64{0.25, -0.5}
	wantVec := slices.Clone(vec)
	chunk := map[string]any{
		"q_2_vec":              vec,
		"extra":                map[string]any{"embedding_input": map[string]any{"fields": []string{"text"}}},
		"doc_id":               "doc-1",
		"id":                   "chunk-1",
		"kb_id":                "producer-kb-1",
		"docnm_kwd":            "sample.md",
		"content_with_weight":  "hello world",
		"create_time":          "2026-08-04 00:00:00",
		"create_timestamp_flt": float64(123.0),
		"question_kwd":         []string{"q1", "q2"},
		"important_kwd":        []string{"k1"},
		"page_num_int":         1,
		"position_int":         2,
		"mom_id":               "parent-1",
		"available_int":        0,
	}

	visible := map[string]any{"id": "visible", "doc_id": "doc-1", "content_with_weight": "visible source"}
	nullAvailability := map[string]any{"id": "null", "doc_id": "doc-1", "available_int": nil}
	enabled := map[string]any{"id": "enabled", "doc_id": "doc-1", "available_int": 1}
	chunks := []map[string]any{chunk, visible, nullAvailability, enabled}
	if _, err := engine.InsertChunks(t.Context(), chunks, "ragflow_chunk_readback_test", "kb-1", ""); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}

	// Each bulk action line is followed by its document.
	lines := bytes.Split(bytes.TrimSpace(bulkBody), []byte("\n"))
	if want := 2 * len(chunks); len(lines) != want {
		t.Fatalf("bulk body has %d lines, want %d", len(lines), want)
	}
	docs := make([]map[string]any, len(chunks))
	for i := range docs {
		if err := json.Unmarshal(lines[2*i+1], &docs[i]); err != nil {
			t.Fatalf("unmarshal bulk document %d: %v", i, err)
		}
	}

	doc := docs[0]
	AssertStoredField(t, doc, "extra", `{"embedding_input":{"fields":["text"]}}`)
	var response R
	if err := json.Unmarshal([]byte(`{"hits":{"hits":[{"_id":"chunk-1","_source":`+string(lines[1])+`}]}}`), &response); err != nil {
		t.Fatal(err)
	}
	got := convert(&response, "")
	if len(got) != 1 {
		t.Fatalf("decoded %d hits, want 1", len(got))
	}
	wantExtra := map[string]any{"embedding_input": map[string]any{"fields": []any{"text"}}}
	AssertStoredField(t, got[0], "extra", wantExtra)
	AssertStoredField(t, engine.GetFields(got, []string{"extra"})["chunk-1"], "extra", wantExtra)

	AssertStoredField(t, doc, "q_2_vec", []any{wantVec[0], wantVec[1]})
	if !slices.Equal(vec, wantVec) {
		t.Fatalf("InsertChunks changed the input vector: %v", vec)
	}
	AssertStoredField(t, doc, "docnm_kwd", "sample.md")
	AssertStoredField(t, doc, "content_with_weight", "hello world")
	AssertStoredField(t, doc, "create_timestamp_flt", float64(123.0))
	AssertStoredField(t, doc, "question_kwd", []any{"q1", "q2"})
	AssertStoredField(t, doc, "important_kwd", []any{"k1"})
	AssertStoredField(t, doc, "page_num_int", float64(1))
	AssertStoredField(t, doc, "position_int", float64(2))
	AssertStoredField(t, doc, "mom_id", "parent-1")
	AssertStoredField(t, doc, "available_int", float64(0))
	AssertStoredField(t, doc, "kb_id", "kb-1")
	for _, stored := range docs[1:] {
		AssertStoredField(t, stored, "available_int", float64(1))
	}
	if _, ok := visible["available_int"]; ok || nullAvailability["available_int"] != nil {
		t.Fatal("InsertChunks must not modify the caller's availability fields")
	}
}
