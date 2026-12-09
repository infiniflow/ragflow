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
	"slices"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component"
)

// TestProjectEngineRowToChunk_KeepsKeywordListsForExtractor: the Extractor
// skips keyword generation when ck["keywords"] exists. Projection must carry
// the lists under the pipeline-internal keys, or a content-only edit
// re-extracts and overwrites the user's keywords.
func TestProjectEngineRowToChunk_KeepsKeywordListsForExtractor(t *testing.T) {
	row := map[string]any{
		"id":                  "c1",
		"content_with_weight": "body",
		"important_kwd":       []interface{}{"manual", "keywords"},
		"question_kwd":        []interface{}{"kept question?"},
	}
	projected := ProjectEngineRowToChunk(row)
	if got, _ := projected["keywords"].([]string); !slices.Equal(got, []string{"manual", "keywords"}) {
		t.Fatalf("keywords = %v, want [manual keywords]", projected["keywords"])
	}
	if got, _ := projected["questions"].([]string); !slices.Equal(got, []string{"kept question?"}) {
		t.Fatalf("questions = %v, want [kept question?]", projected["questions"])
	}
	for _, key := range []string{"important_kwd", "question_kwd"} {
		if _, ok := projected[key]; ok {
			t.Fatalf("%s must not be projected; the Tokenizer is the only writer", key)
		}
	}
}

// TestRunPostChunkNodes_GeneratedKeywordsReachTokenizer: when the Extractor
// generates keywords on an empty-keyword row, the Tokenizer must see them via
// the pipeline-internal `keywords` list, so they are tokenized and embedded.
func TestRunPostChunkNodes_GeneratedKeywordsReachTokenizer(t *testing.T) {
	dsl := dslFromJSON(t, `{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {"keywords": {"enabled": true, "top_n": 3}}}},
	    "Tokenizer:t": {"upstream": ["Extractor:e"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
	  }
	}`)

	var tokenizerSawKeywords []string
	factory := func(name string, _ map[string]any) (runtime.Component, error) {
		return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
			chunks := chunkMapsFromInputs(t, in)
			if name == "Tokenizer" {
				tokenizerSawKeywords, _ = chunks[0]["keywords"].([]string)
				chunks[0]["content_ltks"] = "TOK"
			}
			return map[string]any{"chunks": chunks}, nil
		}}, nil
	}
	direct := func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
		// Simulate the Extractor generating keywords into the list field.
		for _, ck := range req.Chunks {
			ck["keywords"] = []string{"generated", "terms"}
		}
		return map[string]any{"chunks": req.Chunks}, nil
	}

	req := PostChunkRequest{
		DSL: dsl, TenantID: "t1", DatasetID: "kb1", DocName: "d", Language: "English",
	}
	rows := []map[string]any{{"id": "c1", "content_with_weight": "body"}}
	_, err := runPostChunkNodes(context.Background(), nil, req, rows, factory, direct)
	if err != nil {
		t.Fatalf("runPostChunkNodes: %v", err)
	}
	if !slices.Equal(tokenizerSawKeywords, []string{"generated", "terms"}) {
		t.Fatalf("Tokenizer saw keywords %q, want [generated terms]", tokenizerSawKeywords)
	}
}
