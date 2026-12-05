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
	"ragflow/internal/ingestion/component"
)

// TestProjectEngineRowToChunk_KeepsKeywordListsForExtractor is the RED test
// for C8: the Extractor skips keyword generation when ck["important_kwd"]
// exists. Projection must carry the list, not only the joined string, or a
// content-only edit re-extracts and overwrites the user's keywords.
func TestProjectEngineRowToChunk_KeepsKeywordListsForExtractor(t *testing.T) {
	row := map[string]any{
		"id":                  "c1",
		"content_with_weight": "body",
		"important_kwd":       []interface{}{"manual", "keywords"},
		"question_kwd":        []interface{}{"kept question?"},
	}
	projected := ProjectEngineRowToChunk(row)
	if _, ok := projected["important_kwd"]; !ok {
		t.Fatal("important_kwd list must be present for Extractor skip check")
	}
	if _, ok := projected["question_kwd"]; !ok {
		t.Fatal("question_kwd list must be present for Extractor skip check")
	}
	// The joined strings are still needed by the Tokenizer.
	if projected["keywords"] != "manual,keywords" {
		t.Fatalf("keywords = %v, want manual,keywords", projected["keywords"])
	}
}

// TestRunPostChunkNodes_GeneratedKeywordsReachTokenizer is the RED test for
// C9: when the Extractor generates keywords on an empty-keyword row, the
// Tokenizer must see them via the joined `keywords` string, so they are
// tokenized and embedded.
func TestRunPostChunkNodes_GeneratedKeywordsReachTokenizer(t *testing.T) {
	dsl := dslFromJSON(t, `{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {"keywords": {"enabled": true, "top_n": 3}}}},
	    "Tokenizer:t": {"upstream": ["Extractor:e"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
	  }
	}`)

	var tokenizerSawKeywords string
	factory := func(name string, _ map[string]any) (runtime.Component, error) {
		return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
			chunks := chunkMapsFromInputs(t, in)
			if name == "Tokenizer" {
				tokenizerSawKeywords, _ = chunks[0]["keywords"].(string)
				chunks[0]["content_ltks"] = "TOK"
			}
			return map[string]any{"chunks": chunks}, nil
		}}, nil
	}
	direct := func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
		// Simulate the Extractor generating keywords into the array field.
		for _, ck := range req.Chunks {
			ck["important_kwd"] = []string{"generated", "terms"}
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
	if tokenizerSawKeywords != "generated,terms" {
		t.Fatalf("Tokenizer saw keywords %q, want 'generated,terms' (extractor output not bridged)", tokenizerSawKeywords)
	}
}
