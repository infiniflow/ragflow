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

package chunk

import (
	"context"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
)

// TestDeriveFieldsFromDSL_ClearsStaleVector is the RED test for C10: when the
// DSL Tokenizer does not embed (full_text only), no new vector is produced.
// The stale engine vector must be cleared rather than left describing the old
// text.
func TestDeriveFieldsFromDSL_ClearsStaleVector(t *testing.T) {
	dslJSON := []byte(`{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Tokenizer:t"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Tokenizer:t": {"upstream": ["GeneralChunker:c"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {"search_method": ["full_text"]}}}
	  }
	}`)
	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return dslJSON, nil
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				// Simulate a full_text-only Tokenizer: writes tokens, no vector.
				for _, ck := range chunks {
					ck["content_ltks"] = "TOK"
					delete(ck, "q_3_vec")
				}
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	doc := &entity.Document{ParserID: "general"}
	kb := &entity.Knowledgebase{ID: "kb1", TenantID: "t1"}
	d := map[string]interface{}{"content_with_weight": "new text"}
	existing := map[string]interface{}{"q_3_vec": []float64{1, 2, 3}}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	// Stale vector must be explicitly cleared with null (not by omission):
	// ES rejects [] for dense_vector but accepts null; omitting the key would
	// leave the engine's old vector intact on a partial update.
	if v, ok := d["q_3_vec"]; !ok || v != nil {
		t.Fatalf("stale vector q_3_vec = %#v (present=%v), want explicit nil clear", v, ok)
	}
}

// TestDeriveFieldsFromDSL_AppliesParserConfigOverride is the RED test for C4:
// a document's parser_config carries component-level parameter overrides.
// Edits must apply them just as parsing does, or a customized Extractor
// setting is silently reset to DSL defaults on each edit.
func TestDeriveFieldsFromDSL_AppliesParserConfigOverride(t *testing.T) {
	dslJSON := []byte(`{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Extractor:AutoExtractDefault"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Extractor:AutoExtractDefault": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {"keywords": {"enabled": true, "top_n": 3}}}},
	    "Tokenizer:t": {"upstream": ["Extractor:AutoExtractDefault"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
	  }
	}`)
	var extractorTopN float64
	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return dslJSON, nil
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				return map[string]any{"chunks": chunkMapsFromInputs(t, in)}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			if kw, ok := req.ExtractorParams["keywords"].(map[string]any); ok {
				if n, ok := kw["top_n"].(int); ok {
					extractorTopN = float64(n)
				}
			}
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	// Document overrides top_n to 9; DSL default is 3.
	doc := &entity.Document{
		ParserID: "general",
		ParserConfig: entity.JSONMap{
			"Extractor:AutoExtractDefault": map[string]any{
				"keywords": map[string]any{"top_n": 9},
			},
		},
	}
	kb := &entity.Knowledgebase{ID: "kb1", TenantID: "t1"}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", map[string]interface{}{"content_with_weight": "x"}, nil); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractorTopN != 9 {
		t.Fatalf("Extractor top_n = %v, want 9 (document parser_config override not applied)", extractorTopN)
	}
}
