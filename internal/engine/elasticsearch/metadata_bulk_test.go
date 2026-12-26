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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newBulkReplyEngine returns an Engine whose bulk requests are answered with
// body, and whose update-by-query requests are answered with ubqBody.
func newBulkReplyEngine(t *testing.T, ubqBody, bulkBody string) *Engine {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/_update_by_query") {
			_, _ = w.Write([]byte(ubqBody))
			return
		}
		_, _ = w.Write([]byte(bulkBody))
	}))
	t.Cleanup(server.Close)
	return newTestEngine(t, server.URL)
}

func oneMetadata() []map[string]interface{} {
	return []map[string]interface{}{{
		"id":          "doc-1",
		"kb_id":       "kb-1",
		"meta_fields": map[string]interface{}{"author": "alice"},
	}}
}

func TestInsertMetadataReturnsErrorOnBulkItemError(t *testing.T) {
	engine := newBulkReplyEngine(t, `{}`,
		`{"took":1,"errors":true,"items":[{"index":{"_index":"ragflow_doc_meta_t1","_id":"doc-1","status":400,"error":{"type":"document_parsing_exception","reason":"failed to parse field [meta_fields.author]"}}}]}`)

	_, err := engine.InsertMetadata(t.Context(), oneMetadata(), "t1")
	if err == nil {
		t.Fatal("InsertMetadata returned nil for a bulk response with a failed item")
	}
	for _, want := range []string{"ragflow_doc_meta_t1", "1 item errors", "doc-1: failed to parse field"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err.Error(), want)
		}
	}
}

func TestInsertMetadataReportsFailedItemCountBeforeTruncatingReasons(t *testing.T) {
	var items []string
	for i := 0; i < 7; i++ {
		items = append(items, fmt.Sprintf(
			`{"index":{"_id":"doc-%d","status":400,"error":{"reason":"reason-%d"}}}`, i, i))
	}
	body := `{"errors":true,"items":[` + strings.Join(items, ",") + `]}`
	engine := newBulkReplyEngine(t, `{}`, body)

	_, err := engine.InsertMetadata(t.Context(), oneMetadata(), "t1")
	if err == nil {
		t.Fatal("InsertMetadata returned nil for 7 failed items")
	}
	if !strings.Contains(err.Error(), "7 item errors") {
		t.Fatalf("error %q does not report all 7 failed items", err.Error())
	}
	if strings.Contains(err.Error(), "reason-5") || strings.Contains(err.Error(), "reason-6") {
		t.Fatalf("error %q should only show the first 5 reasons", err.Error())
	}
}

func TestInsertMetadataIdentifiesEachFailedDocument(t *testing.T) {
	engine := newBulkReplyEngine(t, `{}`,
		`{"errors":true,"items":[`+
			`{"index":{"_id":"doc-a","status":400,"error":{"reason":"failed to parse field [meta_fields.author]"}}},`+
			`{"index":{"_id":"doc-b","status":400,"error":{"reason":"failed to parse field [meta_fields.author]"}}}]}`)

	_, err := engine.InsertMetadata(t.Context(), oneMetadata(), "t1")
	if err == nil {
		t.Fatal("InsertMetadata returned nil for failed bulk items")
	}
	for _, want := range []string{"doc-a:", "doc-b:", "2 item errors"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err.Error(), want)
		}
	}
}

func TestInsertMetadataSucceedsOnCleanBulkResponse(t *testing.T) {
	engine := newBulkReplyEngine(t, `{}`,
		`{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":201}}]}`)

	if _, err := engine.InsertMetadata(t.Context(), oneMetadata(), "t1"); err != nil {
		t.Fatalf("InsertMetadata returned %v for a clean bulk response", err)
	}
}

func TestUpdateMetadataPropagatesFallbackBulkItemError(t *testing.T) {
	engine := newBulkReplyEngine(t, `{"took":1,"total":0,"updated":0,"failures":[]}`,
		`{"errors":true,"items":[{"index":{"_id":"doc-1","status":400,"error":{"reason":"failed to parse field [meta_fields.author]"}}}]}`)

	err := engine.UpdateMetadata(t.Context(), "doc-1", "kb-1",
		map[string]interface{}{"author": "alice"}, "t1")
	if err == nil {
		t.Fatal("UpdateMetadata returned nil when its insert fallback had a failed item")
	}
	if !strings.Contains(err.Error(), "failed to insert metadata") {
		t.Fatalf("error %q does not wrap the fallback failure", err.Error())
	}
}

func TestUpdateMetadataRejectsIncompleteByQueryResponse(t *testing.T) {
	cases := []struct {
		name         string
		ubqBody      string
		wantContains []string
	}{
		{
			name:         "timed_out with total zero does not fall back to insert",
			ubqBody:      `{"took":1,"total":0,"updated":0,"timed_out":true,"version_conflicts":0,"failures":[]}`,
			wantContains: []string{"timed out", "ragflow_doc_meta_t1"},
		},
		{
			name:         "version_conflicts with total zero does not fall back to insert",
			ubqBody:      `{"took":1,"total":0,"updated":0,"timed_out":false,"version_conflicts":2,"failures":[]}`,
			wantContains: []string{"2 version conflicts", "ragflow_doc_meta_t1"},
		},
		{
			name:         "failures with total zero does not fall back to insert",
			ubqBody:      `{"took":1,"total":0,"updated":0,"timed_out":false,"version_conflicts":0,"failures":[{"index":"ragflow_doc_meta_t1","id":"doc-1","status":400,"cause":{"type":"document_parsing_exception","reason":"failed to parse field [meta_fields.release_date]"}}]}`,
			wantContains: []string{"1 failures", "ragflow_doc_meta_t1", "id=doc-1", "status=400", "failed to parse field"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bulkCalled := false
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/_update_by_query") {
					return searchErrorResponse(http.StatusOK, tc.ubqBody), nil
				}
				bulkCalled = true
				return searchErrorResponse(http.StatusOK, `{"errors":false,"items":[]}`), nil
			})

			err := engine.UpdateMetadata(t.Context(), "doc-1", "kb-1", map[string]interface{}{"release_date": "unknown"}, "t1")
			if err == nil {
				t.Fatalf("UpdateMetadata returned nil for incomplete HTTP 200 response: %s", tc.ubqBody)
			}
			if bulkCalled {
				t.Fatal("UpdateMetadata fell back to InsertMetadata despite incomplete _update_by_query response")
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("error %q does not mention %q", err.Error(), sub)
				}
			}
		})
	}
}

func TestDeleteMetadataKeysRejectsIncompleteByQueryResponse(t *testing.T) {
	cases := []struct {
		name    string
		ubqBody string
		want    string
	}{
		{"timed_out", `{"timed_out":true,"failures":[]}`, "timed out"},
		{"version_conflicts", `{"timed_out":false,"version_conflicts":1,"failures":[]}`, "1 version conflicts"},
		{"failures", `{"timed_out":false,"failures":[{"id":"doc-1","status":429,"cause":{"reason":"queue full"}}]}`, "queue full"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				switch {
				case r.Method == http.MethodHead:
					return searchErrorResponse(http.StatusOK, ""), nil
				case strings.HasSuffix(r.URL.Path, "/_search"):
					return searchErrorResponse(http.StatusOK, `{"hits":{"total":{"value":1},"hits":[{"_id":"doc-1","_source":{"id":"doc-1","kb_id":"kb-1","meta_fields":{"k1":"v1","k2":"v2"}}}]}}`), nil
				case strings.HasSuffix(r.URL.Path, "/_update_by_query"):
					return searchErrorResponse(http.StatusOK, tc.ubqBody), nil
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
					return nil, nil
				}
			})

			err := engine.DeleteMetadataKeys(t.Context(), "doc-1", "kb-1", []string{"k1"}, "t1")
			if err == nil {
				t.Fatalf("DeleteMetadataKeys returned nil for %s", tc.ubqBody)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.want)
			}
		})
	}
}

func TestUpdateChunksByQueryRejectsIncompleteResponse(t *testing.T) {
	cases := []struct {
		name    string
		ubqBody string
		want    string
	}{
		{"timed_out", `{"timed_out":true,"failures":[]}`, "timed out"},
		{"version_conflicts", `{"timed_out":false,"version_conflicts":3,"failures":[]}`, "3 version conflicts"},
		{"failures", `{"timed_out":false,"failures":[{"id":"chunk-1","status":429,"cause":{"reason":"rejected"}}]}`, "id=chunk-1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				switch {
				case r.Method == http.MethodHead:
					return searchErrorResponse(http.StatusOK, ""), nil
				case strings.HasSuffix(r.URL.Path, "/_update_by_query"):
					return searchErrorResponse(http.StatusOK, tc.ubqBody), nil
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
					return nil, nil
				}
			})

			err := engine.UpdateChunks(t.Context(), map[string]interface{}{"doc_id": "doc-1"}, map[string]interface{}{"available_int": 0}, "ragflow_t1", "kb-1")
			if err == nil {
				t.Fatalf("UpdateChunks returned nil for %s", tc.ubqBody)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.want)
			}
		})
	}
}

func TestInsertMetadataRejectsIncompleteOrNon2xxBulkResponses(t *testing.T) {
	cases := []struct {
		name         string
		docs         []map[string]interface{}
		bulkBody     string
		wantContains []string
	}{
		{
			name:         "missing errors key",
			docs:         oneMetadata(),
			bulkBody:     `{"took":1,"items":[{"index":{"_id":"doc-1","status":201}}]}`,
			wantContains: []string{"missing boolean errors field", "ragflow_doc_meta_t1"},
		},
		{
			name: "short items array",
			docs: []map[string]interface{}{
				{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]interface{}{"author": "a"}},
				{"id": "doc-2", "kb_id": "kb-1", "meta_fields": map[string]interface{}{"author": "b"}},
			},
			bulkBody:     `{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":201}}]}`,
			wantContains: []string{"expected 2 items, got 1", "ragflow_doc_meta_t1"},
		},
		{
			name:         "per-item 429 with no error object",
			docs:         oneMetadata(),
			bulkBody:     `{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":429}}]}`,
			wantContains: []string{"1 item errors", "ragflow_doc_meta_t1", "doc-1: status=429"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
				return searchErrorResponse(http.StatusOK, tc.bulkBody), nil
			})
			_, err := engine.InsertMetadata(t.Context(), tc.docs, "t1")
			if err == nil {
				t.Fatalf("InsertMetadata returned nil for %s", tc.bulkBody)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("error %q does not mention %q", err.Error(), sub)
				}
			}
		})
	}
}
