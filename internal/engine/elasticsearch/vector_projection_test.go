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

package elasticsearch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/engine/types"
)

// TestWalkRequestsAndMergesVectorFields pins the ES 9.x read: dense_vector is
// omitted from _source and only returned through the `fields` projection, so a
// walk that asks IncludeVectors must project q_*_vec and merge the hit fields.
func TestWalkRequestsAndMergesVectorFields(t *testing.T) {
	const indexName = "ragflow_tenant-a"

	var openBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		switch {
		case r.Method == http.MethodDelete:
			_, _ = w.Write([]byte(`{"succeeded":true}`))
		case r.URL.Path == "/_search/scroll":
			_, _ = w.Write([]byte(`{"_scroll_id":"c1","timed_out":false,"_shards":{"total":1,"successful":1,"failed":0},"hits":{"total":{"value":1},"hits":[]}}`))
		case r.URL.Path == "/"+indexName+"/_search":
			if err := json.NewDecoder(r.Body).Decode(&openBody); err != nil {
				t.Errorf("decode search body: %v", err)
			}
			_, _ = w.Write([]byte(`{"_scroll_id":"c1","timed_out":false,"_shards":{"total":1,"successful":1,"failed":0},"hits":{"total":{"value":1},"hits":[` +
				`{"_id":"chunk-1","_index":"` + indexName + `",` +
				`"_source":{"content_with_weight":"body","available_int":1},` +
				`"fields":{"q_4_vec":[[0.1,0.2,0.3,0.4]]}}]}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	eng := newTestEngine(t, server.URL)
	var rows []map[string]interface{}
	err := eng.Walk(t.Context(), &types.SearchRequest{
		IndexNames:     []string{indexName},
		KbIDs:          []string{"kb-1"},
		IncludeVectors: true,
		Filter:         map[string]interface{}{"doc_id": "doc-1"},
	}, func(page []map[string]interface{}) error {
		rows = append(rows, page...)
		return nil
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	fields, _ := openBody["fields"].([]interface{})
	if len(fields) != 1 || fields[0] != "q_*_vec" {
		t.Fatalf("search body fields = %v, want [q_*_vec]", openBody["fields"])
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	vec, _ := rows[0]["q_4_vec"].([]interface{})
	if len(vec) != 4 {
		t.Fatalf("q_4_vec = %#v, want the hit fields vector merged", rows[0]["q_4_vec"])
	}
	if rows[0]["content_with_weight"] != "body" {
		t.Fatalf("content = %v, want the source field kept", rows[0]["content_with_weight"])
	}
}

// TestGetChunkWithVectorsRequestsAndMergesVectorFields keeps the single-chunk
// vector read in step with Search/Walk on ES 9.x: the legacy baseline fallback
// calls GetChunkWithVectors to hydrate a walked row without its vector.
func TestGetChunkWithVectorsRequestsAndMergesVectorFields(t *testing.T) {
	const indexName = "ragflow_tenant-a"

	var body map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.URL.Path != "/"+indexName+"/_search" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode search body: %v", err)
		}
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":1},"hits":[` +
			`{"_id":"chunk-1","_index":"` + indexName + `",` +
			`"_source":{"id":"chunk-1","content_with_weight":"body"},` +
			`"fields":{"q_4_vec":[[0.1,0.2,0.3,0.4]]}}]}}`))
	}))
	defer server.Close()

	eng := newTestEngine(t, server.URL)
	raw, err := eng.GetChunkWithVectors(t.Context(), indexName, "chunk-1", []string{"kb-1"})
	if err != nil {
		t.Fatalf("GetChunkWithVectors: %v", err)
	}
	fields, _ := body["fields"].([]interface{})
	if len(fields) != 1 || fields[0] != "q_*_vec" {
		t.Fatalf("search body fields = %v, want [q_*_vec]", body["fields"])
	}
	row, ok := raw.(map[string]interface{})
	if !ok {
		t.Fatalf("GetChunkWithVectors result = %T, want a row map", raw)
	}
	vec, _ := row["q_4_vec"].([]interface{})
	if len(vec) != 4 {
		t.Fatalf("q_4_vec = %#v, want the hit fields vector merged", row["q_4_vec"])
	}
}

// TestGetChunkSkipsVectorFieldsByDefault pins that ordinary single-chunk reads
// do not project or return dense vectors, avoiding unnecessary transfer.
func TestGetChunkSkipsVectorFieldsByDefault(t *testing.T) {
	const indexName = "ragflow_tenant-a"

	var body map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode search body: %v", err)
		}
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":1},"hits":[` +
			`{"_id":"chunk-1","_index":"` + indexName + `",` +
			`"_source":{"id":"chunk-1","content_with_weight":"body"},` +
			`"fields":{"q_4_vec":[[0.1,0.2,0.3,0.4]]}}]}}`))
	}))
	defer server.Close()

	eng := newTestEngine(t, server.URL)
	raw, err := eng.GetChunk(t.Context(), indexName, "chunk-1", []string{"kb-1"})
	if err != nil {
		t.Fatalf("GetChunk: %v", err)
	}
	if _, requested := body["fields"]; requested {
		t.Fatalf("ordinary GetChunk requested fields = %v, want none", body["fields"])
	}
	row, ok := raw.(map[string]interface{})
	if !ok {
		t.Fatalf("GetChunk result = %T, want a row map", raw)
	}
	if _, hasVec := row["q_4_vec"]; hasVec {
		t.Fatalf("ordinary GetChunk returned vector %v, want none", row["q_4_vec"])
	}
}

// TestSearchIncludeCompilationMarkersProjectsMarkerFields pins that an ES
// Search caller asking for markers receives them even when SelectFields omits
// them explicitly.
func TestSearchIncludeCompilationMarkersProjectsMarkerFields(t *testing.T) {
	const indexName = "ragflow_tenant-a"
	var body map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.URL.Path != "/"+indexName+"/_search" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode search body: %v", err)
		}
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
	}))
	defer server.Close()

	eng := newTestEngine(t, server.URL)
	if _, err := eng.Search(t.Context(), &types.SearchRequest{
		IndexNames:                []string{indexName},
		KbIDs:                     []string{"kb-1"},
		SelectFields:              []string{"id", "content_with_weight"},
		IncludeCompilationMarkers: true,
		Filter:                    map[string]interface{}{"doc_id": "doc-1"},
	}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	source, _ := body["_source"].([]interface{})
	fields := make(map[string]bool, len(source))
	for _, field := range source {
		if name, ok := field.(string); ok {
			fields[name] = true
		}
	}
	for _, want := range []string{"id", "content_with_weight", "compile_kwd", "type_kwd", "compilation_template_kind_kwd"} {
		if !fields[want] {
			t.Fatalf("_source fields = %v, want %q", source, want)
		}
	}
}
