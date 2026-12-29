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
	"errors"
	"strings"
	"testing"

	"ragflow/internal/engine/types"
)

func TestCheckBulkResult(t *testing.T) {
	cases := []struct {
		name          string
		resp          map[string]interface{}
		expectedItems int
		wantErr       bool
		wantContains  []string
	}{
		{
			name:          "clean bulk response",
			resp:          map[string]interface{}{"errors": false, "items": []interface{}{map[string]interface{}{"index": map[string]interface{}{"_id": "doc-1", "status": float64(201)}}}},
			expectedItems: 1,
		},
		{
			name:          "missing errors boolean",
			resp:          map[string]interface{}{"items": []interface{}{map[string]interface{}{"index": map[string]interface{}{"_id": "doc-1", "status": float64(201)}}}},
			expectedItems: 1,
			wantErr:       true,
			wantContains:  []string{"missing boolean errors field", "ragflow_doc_meta_t1"},
		},
		{
			name:          "short items array",
			resp:          map[string]interface{}{"errors": false, "items": []interface{}{map[string]interface{}{"index": map[string]interface{}{"_id": "doc-1", "status": float64(201)}}}},
			expectedItems: 2,
			wantErr:       true,
			wantContains:  []string{"incomplete", "expected 2 items, got 1", "ragflow_doc_meta_t1"},
		},
		{
			name:          "non-2xx status without error object",
			resp:          map[string]interface{}{"errors": false, "items": []interface{}{map[string]interface{}{"index": map[string]interface{}{"_id": "doc-1", "status": float64(429)}}}},
			expectedItems: 1,
			wantErr:       true,
			wantContains:  []string{"1 item errors", "ragflow_doc_meta_t1", "doc-1: status=429"},
		},
		{
			name: "errors true with item error details",
			resp: map[string]interface{}{
				"errors": true,
				"items": []interface{}{
					map[string]interface{}{
						"index": map[string]interface{}{
							"_id":    "doc-1",
							"status": float64(400),
							"error":  map[string]interface{}{"reason": "failed to parse field"},
						},
					},
				},
			},
			expectedItems: 1,
			wantErr:       true,
			wantContains:  []string{"1 item errors", "ragflow_doc_meta_t1", "doc-1: failed to parse field", "status=400"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckBulkResult("elasticsearch", tc.resp, "ragflow_doc_meta_t1", tc.expectedItems)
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

func TestCheckByQueryResult(t *testing.T) {
	failureItem := map[string]interface{}{
		"index":  "ragflow_doc_meta_t1",
		"id":     "doc-1",
		"status": float64(400),
		"cause": map[string]interface{}{
			"type":   "document_parsing_exception",
			"reason": "failed to parse field [meta_fields.release_date]",
		},
	}
	cases := []struct {
		name               string
		result             map[string]interface{}
		wantErr            bool
		wantVersionConfErr bool
		wantContains       []string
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
			name:         "timed out also preserves failure details",
			result:       map[string]interface{}{"timed_out": true, "failures": []interface{}{failureItem}},
			wantErr:      true,
			wantContains: []string{"timed out", "1 failures", "id=doc-1", "status=400", "failed to parse field"},
		},
		{
			name:               "pure version conflict with zero updates wraps ErrVersionConflict",
			result:             map[string]interface{}{"total": float64(1), "updated": float64(0), "version_conflicts": float64(2)},
			wantErr:            true,
			wantVersionConfErr: true,
			wantContains:       []string{"2 version conflicts", "ragflow_doc_meta_t1"},
		},
		{
			name:               "version conflict without explicit updated count does not wrap ErrVersionConflict",
			result:             map[string]interface{}{"version_conflicts": float64(1)},
			wantErr:            true,
			wantVersionConfErr: false,
			wantContains:       []string{"1 version conflicts", "ragflow_doc_meta_t1"},
		},
		{
			name:               "version conflict with malformed updated count does not wrap ErrVersionConflict",
			result:             map[string]interface{}{"updated": "0", "version_conflicts": float64(1)},
			wantErr:            true,
			wantVersionConfErr: false,
			wantContains:       []string{"1 version conflicts", "ragflow_doc_meta_t1"},
		},
		{
			name:         "version conflict with failures preserves failure details and does not wrap pure ErrVersionConflict",
			result:       map[string]interface{}{"total": float64(2), "updated": float64(0), "version_conflicts": float64(1), "failures": []interface{}{failureItem}},
			wantErr:      true,
			wantContains: []string{"1 version conflicts", "1 failures", "id=doc-1", "status=400", "failed to parse field"},
		},
		{
			name:         "document failure with structured cause",
			result:       map[string]interface{}{"failures": []interface{}{failureItem}},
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
			if errors.Is(err, types.ErrVersionConflict) != tc.wantVersionConfErr {
				t.Fatalf("errors.Is(err, ErrVersionConflict) = %t, want %t (err=%v)", errors.Is(err, types.ErrVersionConflict), tc.wantVersionConfErr, err)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("err = %q, want substring %q", err.Error(), sub)
				}
			}
		})
	}
}
