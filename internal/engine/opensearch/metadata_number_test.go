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
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
)

func TestSearchMetadataPreservesLargeNumbers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"hits":{"total":{"value":1},"hits":[{"_id":"doc-1","_index":"ragflow_doc_meta_t1","_score":1.0,"_source":{"id":"doc-1","kb_id":"kb-1","meta_fields":{"knowledgeId":2032273011357839367}}}]}}`)
	}))
	defer srv.Close()

	engine := newTestEngine(t, srv.URL)
	result, err := engine.SearchMetadata(context.Background(), &types.SearchMetadataRequest{
		TenantID: "t1",
		Limit:    10,
		Filter:   map[string]interface{}{"kb_id": "kb-1"},
	})
	if err != nil {
		t.Fatalf("SearchMetadata: %v", err)
	}
	if len(result.MetadataRecords) != 1 {
		t.Fatalf("records = %d, want 1", len(result.MetadataRecords))
	}
	meta, ok := result.MetadataRecords[0]["meta_fields"].(map[string]interface{})
	if !ok {
		t.Fatalf("meta_fields missing: %#v", result.MetadataRecords[0])
	}
	if meta["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", meta["knowledgeId"], meta["knowledgeId"])
	}
}

func TestMapToSearchResponseWithNumbers(t *testing.T) {
	raw := `{"hits":{"total":{"value":1},"hits":[{"_id":"doc-1","_source":{"meta_fields":{"knowledgeId":2032273011357839367}}}]}}`
	var decoded map[string]interface{}
	if err := common.UnmarshalJSONWithNumber([]byte(raw), &decoded); err != nil {
		t.Fatal(err)
	}
	resp, err := mapToSearchResponseWithNumbers(decoded)
	if err != nil {
		t.Fatalf("mapToSearchResponseWithNumbers: %v", err)
	}
	meta := resp.Hits.Hits[0].Source["meta_fields"].(map[string]interface{})
	if meta["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", meta["knowledgeId"], meta["knowledgeId"])
	}
}
