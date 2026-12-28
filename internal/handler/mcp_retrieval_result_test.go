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

package handler

import (
	"encoding/json"
	"reflect"
	"testing"

	"ragflow/internal/mcp"
	"ragflow/internal/service"
)

func TestMCPRetrievalResult(t *testing.T) {
	req := mcp.RetrievalRequest{Question: "question", Page: 2, PageSize: 10, SimilarityThreshold: .2, VectorSimilarityWeight: .3, Keyword: true}
	raw := map[string]any{"id": "chunk", "dataset_id": "dataset", "document_id": "doc", "document_keyword": "file.txt", "custom": 42}
	metadata := map[string]map[string]any{"doc": {"document_id": "doc", "meta_fields": map[string]any{"author": "Ada"}}}
	result := mcpRetrievalResult(req, []string{"dataset"}, &service.SearchDatasetsResponse{Chunks: []map[string]any{raw}, Total: 21}, map[string]string{"dataset": "Dataset"}, metadata)
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	chunk := got["chunks"].([]any)[0].(map[string]any)
	if chunk["dataset_name"] != "Dataset" || chunk["document_name"] != "file.txt" || chunk["custom"] != float64(42) || chunk["document_metadata"] == nil {
		t.Fatalf("chunk: %s", b)
	}
	if _, ok := raw["dataset_name"]; ok {
		t.Fatal("mutated service response")
	}
	if !reflect.DeepEqual(got["pagination"], map[string]any{"page": float64(2), "page_size": float64(10), "total_chunks": float64(21), "total_pages": float64(3)}) {
		t.Fatalf("pagination: %s", b)
	}
	if got["query_info"].(map[string]any)["vector_weight"] != .3 {
		t.Fatalf("query: %s", b)
	}
	empty := mcpRetrievalResult(req, []string{"dataset"}, &service.SearchDatasetsResponse{}, nil, nil)
	b, _ = json.Marshal(empty)
	if empty.Chunks == nil || string(b) == "" {
		t.Fatalf("empty: %s", b)
	}
}
