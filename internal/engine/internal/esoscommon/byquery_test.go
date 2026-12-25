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

package esoscommon

import (
	"strings"
	"testing"
)

func TestCheckByQueryResult(t *testing.T) {
	cases := []struct {
		name         string
		result       map[string]interface{}
		wantErr      bool
		wantContains []string
	}{
		{
			name:   "clean response",
			result: map[string]interface{}{"total": float64(2), "updated": float64(2), "timed_out": false, "version_conflicts": float64(0), "failures": []interface{}{}},
		},
		{
			name:         "timed out",
			result:       map[string]interface{}{"timed_out": true},
			wantErr:      true,
			wantContains: []string{"elasticsearch", "update metadata by query", "timed out", "ragflow_doc_meta_t1"},
		},
		{
			name:         "version conflicts",
			result:       map[string]interface{}{"total": float64(1), "version_conflicts": float64(2)},
			wantErr:      true,
			wantContains: []string{"2 version conflicts", "ragflow_doc_meta_t1"},
		},
		{
			name: "document failure with structured cause",
			result: map[string]interface{}{
				"failures": []interface{}{
					map[string]interface{}{
						"index":  "ragflow_doc_meta_t1",
						"id":     "doc-1",
						"status": float64(400),
						"cause": map[string]interface{}{
							"type":   "document_parsing_exception",
							"reason": "failed to parse field [meta_fields.release_date]",
						},
					},
				},
			},
			wantErr:      true,
			wantContains: []string{"1 failures", "ragflow_doc_meta_t1", "id=doc-1", "status=400", "failed to parse field"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckByQueryResult("elasticsearch", tc.result, "ragflow_doc_meta_t1", "update metadata by query")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("err = %q, want substring %q", err.Error(), sub)
				}
			}
		})
	}
}
