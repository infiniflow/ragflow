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
	"ragflow/internal/ingestion/component/schema"
)

// builtinDSLJSON is a BuiltIn-shaped pipeline: it has a ParserID (no canvas)
// and carries the same Chunker/Tokenizer nodes as a custom canvas.
func builtinDSLJSON() []byte {
	return []byte(`{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Tokenizer:t"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Tokenizer:t": {"upstream": ["GeneralChunker:c"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
	  }
	}`)
}

// TestDeriveFieldsFromDSL_BuiltinParser is the RED test for BuiltIn support:
// a document with PipelineID=nil but ParserID="general" must still load its
// DSL and derive fields. A wrong implementation that rejects a nil PipelineID
// (instead of loading the builtin DSL via parser_id) would leave
// d["content_ltks"] unset.
func TestDeriveFieldsFromDSL_BuiltinParser(t *testing.T) {
	var gotIsPipeline bool
	var gotParserID string
	svc := &ChunkService{
		loadPipelineDSLFunc: func(_ context.Context, isPipeline bool, parserID string, _ *string, _ *string) ([]byte, error) {
			gotIsPipeline = isPipeline
			gotParserID = parserID
			return builtinDSLJSON(), nil
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				chunks[0]["content_ltks"] = "BUILTIN_TOK"
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	doc := &entity.Document{ParserID: "general", PipelineID: nil}
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}
	d := map[string]interface{}{"content_with_weight": "hello"}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, nil); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if gotIsPipeline {
		t.Fatal("builtin doc was treated as pipeline")
	}
	if gotParserID != "general" {
		t.Fatalf("parserID = %q, want general", gotParserID)
	}
	if d["content_ltks"] != "BUILTIN_TOK" {
		t.Fatalf("content_ltks = %v, want BUILTIN_TOK (builtin DSL derivation did not run)", d["content_ltks"])
	}
}

// The API must update an existing row even when the same text would be
// filtered out as an empty chunk during ingestion.
func TestDeriveFieldsFromDSL_ClearChunkText(t *testing.T) {
	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return builtinDSLJSON(), nil
		},
		postChunkFactoryFunc: func(string, map[string]any) (runtime.Component, error) {
			// A dry run without a dataset ID needs neither an analyzer nor a model.
			return component.NewTokenizerComponent(map[string]any{"search_method": []string{"embedding"}})
		},
	}
	name := "example.txt"
	doc := &entity.Document{ParserID: "general", Name: &name}
	existing := map[string]any{
		"id": "row", "content_with_weight": "previous text",
		"content_ltks": "previous text", "content_sm_ltks": "previous text",
		"summary": "previous summary", "q_2_vec": []float64{1, 2},
	}
	for _, text := range []string{"", " "} {
		edit := map[string]any{"content_with_weight": text}
		if err := svc.deriveFieldsFromDSL(t.Context(), doc, &entity.Knowledgebase{}, "English", edit, existing); err != nil {
			t.Fatalf("clear text to %q: %v", text, err)
		}
		if edit["content_with_weight"] != text {
			t.Errorf("edited text = %q, want %q", edit["content_with_weight"], text)
		}
		for _, key := range []string{"content_ltks", "content_sm_ltks", "summary"} {
			if edit[key] != "" {
				t.Errorf("edit[%q] = %#v, want explicit clear", key, edit[key])
			}
		}
		if v, ok := edit["q_2_vec"]; !ok || v != nil {
			t.Errorf("vector = %#v, present = %t, want explicit null", v, ok)
		}
	}
}

// TestDeriveFieldsFromDSL_PipelineUsesVersionID is the adversarial versioning
// fixture: a Pipeline doc with PipelineVersionID must pass it to the DSL
// loader so edits use the same pinned canvas version as the parse.
func TestDeriveFieldsFromDSL_PipelineUsesVersionID(t *testing.T) {
	var gotIsPipeline bool
	var gotVersionID string
	svc := &ChunkService{
		loadPipelineDSLFunc: func(_ context.Context, isPipeline bool, _ string, _ *string, versionID *string) ([]byte, error) {
			gotIsPipeline = isPipeline
			if versionID != nil {
				gotVersionID = *versionID
			}
			return builtinDSLJSON(), nil
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	pid := "canvas-1"
	vid := "version-7"
	doc := &entity.Document{ParserID: "general", PipelineID: &pid, PipelineVersionID: &vid}
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", map[string]interface{}{"content_with_weight": "x"}, nil); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if !gotIsPipeline {
		t.Fatal("pipeline doc was not treated as pipeline")
	}
	if gotVersionID != "version-7" {
		t.Fatalf("versionID = %q, want version-7 (pinned version must be used)", gotVersionID)
	}
}

// TestDeriveFieldsFromDSL_UnknownParserFails is the adversarial ownership/type
// fixture: an unknown builtin parserID must surface an error (no silent
// fallback that would skip derivation).
func TestDeriveFieldsFromDSL_UnknownParserFails(t *testing.T) {
	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return nil, context.DeadlineExceeded // stand-in for LoadPipelineDSL error
		},
	}
	doc := &entity.Document{ParserID: "no-such-parser", PipelineID: nil}
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}
	err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", map[string]interface{}{"content_with_weight": "x"}, nil)
	if err == nil {
		t.Fatal("unknown parser must fail, got nil error")
	}
}

// TestDeriveFieldsFromDSL_DocNil_Fails is the nil-input corner case.
func TestDeriveFieldsFromDSL_DocNil_Fails(t *testing.T) {
	svc := &ChunkService{}
	if err := svc.deriveFieldsFromDSL(context.Background(), nil, &entity.Knowledgebase{}, "English", map[string]interface{}{}, nil); err == nil {
		t.Fatal("nil doc must fail")
	}
}

// TestProjectEngineRowToChunk_SanitizesEngineOnlyFields is the adversarial
// fixture for the engine-row decode bug: a real engine row has top_int as a
// scalar float64 and position_int as nested lists. Projecting the raw row into
// the component would fail ChunkDoc decode (top_int expects []int). Projection
// must drop engine-only fields that the components do not consume.
func TestProjectEngineRowToChunk_SanitizesEngineOnlyFields(t *testing.T) {
	row := map[string]any{
		"id":                  "c1",
		"content_with_weight": "body",
		"important_kwd":       []interface{}{"k1"},
		"question_kwd":        []interface{}{"q1"},
		"top_int":             float64(7), // engine scalar, ChunkDoc expects []int
		"position_int":        []interface{}{[]interface{}{1.0, 2.0}},
		"page_num_int":        []interface{}{1.0},
		"chunk_order_int":     3,
		"available_int":       1,
	}
	projected := ProjectEngineRowToChunk(row)

	// The projected map must decode through the real ChunkDoc decoder the
	// components use, not a lenient local struct that would accept scalar
	// top_int which ChunkDoc rejects.
	if _, err := schema.ChunkDocFromMap(projected); err != nil {
		t.Fatalf("projected map fails real ChunkDoc decode: %v", err)
	}
	if _, ok := projected["top_int"]; ok {
		t.Fatal("top_int (engine-only scalar) must be dropped from component input")
	}
	if _, ok := projected["position_int"]; ok {
		t.Fatal("position_int (engine-only) must be dropped from component input")
	}
	if _, ok := projected["page_num_int"]; ok {
		t.Fatal("page_num_int (engine-only) must be dropped from component input")
	}
	if projected["text"] != "body" {
		t.Fatalf("text = %v, want body", projected["text"])
	}
}
