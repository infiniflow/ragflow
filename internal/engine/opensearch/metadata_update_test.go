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
