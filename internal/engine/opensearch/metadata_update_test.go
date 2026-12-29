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
	"net/http"
	"strings"
	"testing"
)

func TestCheckUpdateByQueryResult(t *testing.T) {
	cases := []struct {
		name    string
		result  map[string]interface{}
		wantErr bool
	}{
		{
			name:   "clean response",
			result: map[string]interface{}{"total": float64(1), "timed_out": false},
		},
		{
			name:    "timed out",
			result:  map[string]interface{}{"timed_out": true},
			wantErr: true,
		},
		{
			name:    "version conflicts",
			result:  map[string]interface{}{"version_conflicts": float64(1)},
			wantErr: true,
		},
		{
			name:    "document failures",
			result:  map[string]interface{}{"failures": []interface{}{map[string]interface{}{"cause": "boom"}}},
			wantErr: true,
		},
		{
			name:   "empty failure list",
			result: map[string]interface{}{"failures": []interface{}{}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkUpdateByQueryResult(tc.result, "ragflow_meta", "update metadata by query")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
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
		{"version_conflicts", `{"timed_out":false,"version_conflicts":2,"failures":[]}`, "2 version conflicts"},
		{"failures", `{"timed_out":false,"failures":[{"id":"chunk-9","status":429,"cause":{"reason":"queue full"}}]}`, "id=chunk-9"},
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
	one := []map[string]interface{}{{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]interface{}{"author": "a"}}}
	two := []map[string]interface{}{
		{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]interface{}{"author": "a"}},
		{"id": "doc-2", "kb_id": "kb-1", "meta_fields": map[string]interface{}{"author": "b"}},
	}
	cases := []struct {
		name         string
		docs         []map[string]interface{}
		bulkBody     string
		wantContains []string
	}{
		{
			name:         "missing errors key",
			docs:         one,
			bulkBody:     `{"took":1,"items":[{"index":{"_id":"doc-1","status":201}}]}`,
			wantContains: []string{"missing boolean errors field", "ragflow_doc_meta_t1"},
		},
		{
			name:         "short items array",
			docs:         two,
			bulkBody:     `{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":201}}]}`,
			wantContains: []string{"expected 2 items, got 1", "ragflow_doc_meta_t1"},
		},
		{
			name:         "per-item 429 with no error object",
			docs:         one,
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

func TestUpdateMetadataRejectsMissingTotal(t *testing.T) {
	bulkCalled := false
	engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/_update_by_query") {
			return searchErrorResponse(http.StatusOK, `{}`), nil
		}
		bulkCalled = true
		return searchErrorResponse(http.StatusOK, `{"errors":false,"items":[]}`), nil
	})
	err := engine.UpdateMetadata(t.Context(), "doc-1", "kb-1", map[string]interface{}{"author": "alice"}, "t1")
	if err == nil || !strings.Contains(err.Error(), "missing total") {
		t.Fatalf("err = %v, want missing total error", err)
	}
	if bulkCalled {
		t.Fatal("UpdateMetadata fell back to InsertMetadata despite missing total")
	}
}
