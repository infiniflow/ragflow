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

package opensearch

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"ragflow/internal/server/config"
)

func newSigV4ParamEngine(t *testing.T, handler http.HandlerFunc) *Engine {
	t.Helper()
	return newTestOpenSearchEngine(t, handler, &config.OpenSearchConfig{AuthType: "aws_sigv4"})
}

func TestSigV4DoSearch(t *testing.T) {
	for _, tc := range []struct {
		name        string
		response    string
		wantErrPart string
	}{
		{
			name:     "moves params to body",
			response: `{"_shards":{"total":1,"successful":1,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`,
		},
		{
			name:        "rejects shard failure",
			response:    `{"_shards":{"total":2,"successful":1,"failed":1},"hits":{"total":{"value":0},"hits":[]}}`,
			wantErrPart: "shard",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rawQuery, body string
			engine := newSigV4ParamEngine(t, func(w http.ResponseWriter, r *http.Request) {
				rawQuery = r.URL.RawQuery
				raw, _ := io.ReadAll(r.Body)
				body = string(raw)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			})

			_, err := engine.doSearch(t.Context(), []string{"idx"}, strings.NewReader(`{"query":{"match_all":{}}}`), map[string]string{
				"track_total_hits":             "true",
				"allow_partial_search_results": "false",
			})
			if tc.wantErrPart != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrPart) {
					t.Fatalf("doSearch() error = %v, want %q", err, tc.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("doSearch() error = %v", err)
			}
			if strings.Contains(rawQuery, "track_total_hits") || strings.Contains(rawQuery, "allow_partial_search_results") {
				t.Fatalf("SigV4 search query should not carry those params, got %q", rawQuery)
			}
			var decoded map[string]interface{}
			if err := json.Unmarshal([]byte(body), &decoded); err != nil {
				t.Fatalf("decode search body: %v", err)
			}
			if decoded["track_total_hits"] != true {
				t.Fatalf("track_total_hits = %#v, want true in body", decoded["track_total_hits"])
			}
		})
	}
}

func TestSigV4DoBulkUsesExplicitRefresh(t *testing.T) {
	var bulkQuery string
	var paths []string
	engine := newSigV4ParamEngine(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/_bulk" {
			bulkQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(bulkOKBody))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})

	body := "{\"index\":{\"_index\":\"idx\",\"_id\":\"1\"}}\n{}\n"
	if _, err := engine.doBulk(t.Context(), strings.NewReader(body), "wait_for"); err != nil {
		t.Fatalf("doBulk() error = %v", err)
	}
	if bulkQuery != "" {
		t.Fatalf("SigV4 bulk must not set refresh in query, got %q", bulkQuery)
	}
	refreshed := false
	for _, path := range paths {
		if strings.HasSuffix(path, "/_refresh") {
			refreshed = true
		}
	}
	if !refreshed {
		t.Fatalf("expected explicit /_refresh after bulk, got %v", paths)
	}
}

func TestSigV4DoUpdateRetriesConflict(t *testing.T) {
	var calls int
	var query string
	engine := newSigV4ParamEngine(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"version conflict"}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":"updated"}`))
	})

	_, err := engine.doUpdate(t.Context(), "idx", "1", strings.NewReader(`{"doc":{"x":1}}`), "", map[string]string{
		"retry_on_conflict": "3",
	})
	if err != nil {
		t.Fatalf("doUpdate() error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("doUpdate calls = %d, want 2 (conflict then success)", calls)
	}
	if strings.Contains(query, "retry_on_conflict") {
		t.Fatalf("SigV4 update must not set retry_on_conflict in query, got %q", query)
	}
}

func TestSigV4DoUpdateByQueryMovesConflictsToBody(t *testing.T) {
	var query, body string
	var refreshed bool
	engine := newSigV4ParamEngine(t, refreshAwareHandler(&refreshed, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		_, _ = w.Write([]byte(`{"updated":1}`))
	}))

	if _, err := engine.doUpdateByQuery(t.Context(), []string{"idx"}, strings.NewReader(`{"query":{"match_all":{}}}`)); err != nil {
		t.Fatalf("doUpdateByQuery() error = %v", err)
	}
	if strings.Contains(query, "conflicts") || strings.Contains(query, "refresh") {
		t.Fatalf("SigV4 update_by_query must not set conflicts/refresh in query, got %q", query)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode update_by_query body: %v", err)
	}
	if decoded["conflicts"] != "proceed" {
		t.Fatalf("conflicts = %#v, want proceed in body", decoded["conflicts"])
	}
	if !refreshed {
		t.Fatal("expected explicit /_refresh after update_by_query")
	}
}

func TestSigV4DoDeleteByQueryRetriesConflict(t *testing.T) {
	var calls int
	var refreshed bool
	engine := newSigV4ParamEngine(t, refreshAwareHandler(&refreshed, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"deleted":1,"version_conflicts":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"deleted":1}`))
	}))

	result, err := engine.doDeleteByQuery(t.Context(), []string{"idx"}, strings.NewReader(`{"query":{"match_all":{}}}`))
	if err != nil {
		t.Fatalf("doDeleteByQuery() error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("doDeleteByQuery calls = %d, want 2 (conflict then success)", calls)
	}
	if !refreshed {
		t.Fatal("expected explicit /_refresh after delete_by_query")
	}
	if result["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2", result["deleted"])
	}
}

func TestSigV4BodyHelpersPreserveLargeNumbers(t *testing.T) {
	body := []byte(`{"query":{"term":{"id":9007199254740993}},"track_total_hits":false}`)
	searchBody, err := setSearchBodyField(body, "track_total_hits", "true")
	if err != nil {
		t.Fatalf("setSearchBodyField() error = %v", err)
	}
	if !strings.Contains(string(searchBody), "9007199254740993") {
		t.Fatalf("search body lost large integer precision: %s", searchBody)
	}

	updateBody, err := ensureBodyField([]byte(`{"query":{"term":{"id":9007199254740993}}}`), "conflicts", "proceed")
	if err != nil {
		t.Fatalf("ensureBodyField() error = %v", err)
	}
	if !strings.Contains(string(updateBody), "9007199254740993") {
		t.Fatalf("update body lost large integer precision: %s", updateBody)
	}
}

func TestSigV4UpdateChunksByQueryUsesBodyConflicts(t *testing.T) {
	var query, body string
	var refreshed bool
	engine := newSigV4ParamEngine(t, refreshAwareHandler(&refreshed, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		_, _ = w.Write([]byte(`{"updated":1}`))
	}))

	err := engine.updateChunksByQuery(t.Context(), "idx", map[string]interface{}{"id": "c1"}, map[string]interface{}{"content_with_weight": "hello"})
	if err != nil {
		t.Fatalf("updateChunksByQuery() error = %v", err)
	}
	if strings.Contains(query, "conflicts") || strings.Contains(query, "refresh") || strings.Contains(query, "slices") {
		t.Fatalf("SigV4 update_by_query must not set conflicts/refresh/slices in query, got %q", query)
	}
	if !strings.Contains(body, `"conflicts":"proceed"`) {
		t.Fatalf("update_by_query body missing conflicts=proceed: %s", body)
	}
	if !refreshed {
		t.Fatal("expected explicit /_refresh after update_by_query")
	}
}

func TestSigV4DoDeleteByQueryReportsPartialOnExhaustion(t *testing.T) {
	var refreshed bool
	engine := newSigV4ParamEngine(t, refreshAwareHandler(&refreshed, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"deleted":1,"version_conflicts":1}`))
	}))

	_, err := engine.doDeleteByQuery(t.Context(), []string{"idx"}, strings.NewReader(`{"query":{"match_all":{}}}`))
	if err == nil || !strings.Contains(err.Error(), "after deleting 4") {
		t.Fatalf("doDeleteByQuery() error = %v, want partial deletion count", err)
	}
	if !refreshed {
		t.Fatal("expected refresh during conflict retries")
	}
}
