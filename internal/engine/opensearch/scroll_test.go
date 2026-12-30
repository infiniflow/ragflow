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
	"net/http"
	"reflect"
	"testing"
)

type metadataScrollCapture struct {
	indexName    string
	firstReqBody map[string]any
	closedCursor string
	step         int
}

func (c *metadataScrollCapture) handle(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	if r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll" {
		var payload struct {
			IDs []string `json:"scroll_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil && len(payload.IDs) == 1 {
			c.closedCursor = payload.IDs[0]
		}
		return searchErrorResponse(http.StatusOK, `{"succeeded":true}`), nil
	}
	c.step++
	switch c.step {
	case 1:
		return c.handleOpen(t, r)
	case 2:
		if r.URL.Path != "/_search/scroll" {
			t.Fatalf("expected continuation request, got %s", r.URL.Path)
		}
		return searchErrorResponse(http.StatusOK, `{"_scroll_id":"os-c2","timed_out":false,"_shards":{"failed":0},"hits":{"hits":[]}}`), nil
	default:
		t.Fatalf("unexpected request #%d: %s %s", c.step, r.Method, r.URL)
		return nil, nil
	}
}

func (c *metadataScrollCapture) handleOpen(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	if r.URL.Path != "/"+c.indexName+"/_search" || r.URL.Query().Get("scroll") == "" || r.URL.Query().Get("allow_partial_search_results") != "false" {
		t.Fatalf("unexpected open scroll request: %s %s", r.Method, r.URL)
	}
	if err := json.NewDecoder(r.Body).Decode(&c.firstReqBody); err != nil {
		t.Fatalf("decode open request: %v", err)
	}
	body := `{"_scroll_id":"os-c1","timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"doc-1","_index":"` + c.indexName + `","_source":{"meta_fields":{"team":"core"}}}]}}`
	return searchErrorResponse(http.StatusOK, body), nil
}

func TestOpenSearchWalkMetadataScrollsByKB(t *testing.T) {
	capture := &metadataScrollCapture{indexName: "ragflow_doc_meta_tenant-os"}
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		return capture.handle(t, r)
	})

	var rows []map[string]any
	err := eng.WalkMetadata(t.Context(), "tenant-os", []string{"kb-a", "kb-b"}, func(page []map[string]any) error {
		rows = append(rows, page...)
		return nil
	})
	if err != nil {
		t.Fatalf("WalkMetadata: %v", err)
	}
	if len(rows) != 1 || rows[0]["id"] != "doc-1" {
		t.Fatalf("rows = %v, want single doc-1 row", rows)
	}
	if capture.closedCursor != "os-c2" {
		t.Fatalf("closed cursor = %q, want os-c2", capture.closedCursor)
	}
	query, _ := capture.firstReqBody["query"].(map[string]any)
	terms, _ := query["terms"].(map[string]any)
	if !reflect.DeepEqual(terms["kb_id"], []any{"kb-a", "kb-b"}) {
		t.Fatalf("query = %v, want kb_id terms filter", query)
	}
}

func TestOpenSearchWalkMetadataMissingIndexAndValidation(t *testing.T) {
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		return searchErrorResponse(http.StatusNotFound, `{"error":{"type":"index_not_found_exception"}}`), nil
	})

	if err := eng.WalkMetadata(t.Context(), "", []string{"kb-1"}, func([]map[string]any) error { return nil }); err == nil {
		t.Fatal("expected error for empty tenant id")
	}
	if err := eng.WalkMetadata(t.Context(), "tenant-os", []string{"kb-1"}, nil); err == nil {
		t.Fatal("expected error for nil visitor")
	}
	called := false
	if err := eng.WalkMetadata(t.Context(), "tenant-os", []string{"kb-1"}, func([]map[string]any) error {
		called = true
		return nil
	}); err != nil {
		t.Fatalf("missing metadata index should yield empty walk, got: %v", err)
	}
	if called {
		t.Fatal("visitor should not be invoked for missing metadata index")
	}
}
