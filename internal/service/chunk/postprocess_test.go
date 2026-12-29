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
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"

	"gorm.io/gorm"
)

// ---- stub components -------------------------------------------------------

type recordingComponent struct {
	name   string
	invoke func(map[string]any) (map[string]any, error)
	seen   *[]string
}

func (c *recordingComponent) Invoke(_ context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	*c.seen = append(*c.seen, c.name)
	return c.invoke(inputs)
}

func chunkMapsFromInputs(t *testing.T, inputs map[string]any) []map[string]any {
	t.Helper()
	raw, ok := inputs["chunks"]
	if !ok {
		t.Fatalf("inputs missing 'chunks'")
	}
	switch v := raw.(type) {
	case []map[string]any:
		return v
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, it := range v {
			m, ok := it.(map[string]any)
			if !ok {
				t.Fatalf("chunk element %T, want map", it)
			}
			out = append(out, m)
		}
		return out
	default:
		t.Fatalf("chunks type %T, want []map[string]any", raw)
	}
	return nil
}

// directStubWith returns a PostChunkDirectFunc stub that records calls and
// applies an optional transform to the first chunk.
func directStubWith(seen *[]string, transform func(map[string]any)) component.PostChunkDirectFunc {
	return func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
		*seen = append(*seen, "Extractor")
		if len(req.Chunks) > 0 && transform != nil {
			transform(req.Chunks[0])
		}
		return map[string]any{"chunks": req.Chunks}, nil
	}
}

func dslFromJSON(t *testing.T, s string) entity.JSONMap {
	t.Helper()
	var m entity.JSONMap
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("decode DSL: %v", err)
	}
	return m
}

const chainDSLWithExtractor = `{
  "components": {
    "File": {"upstream": [], "downstream": ["Parser:p"], "obj": {"component_name": "File", "params": {}}},
    "Parser:p": {"upstream": ["File"], "downstream": ["GeneralChunker:c"], "obj": {"component_name": "Parser", "params": {}}},
    "GeneralChunker:c": {"upstream": ["Parser:p"], "downstream": ["Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {"keywords": {"top_n": 5}}}},
    "Tokenizer:t": {"upstream": ["Extractor:e"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {"fields": ["text", "summary"]}}}
  }
}`

const chainDSLWithCompiler = `{
  "components": {
    "GeneralChunker:c": {"upstream": [], "downstream": ["Compiler:k"], "obj": {"component_name": "GeneralChunker", "params": {}}},
    "Compiler:k": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Compiler", "params": {}}},
    "Tokenizer:t": {"upstream": ["Compiler:k"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
  }
}`

const chainDSLNoExtractor = `{
  "components": {
    "QAChunker:q": {"upstream": [], "downstream": ["Tokenizer:t"], "obj": {"component_name": "QAChunker", "params": {}}},
    "Tokenizer:t": {"upstream": ["QAChunker:q"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
  }
}`

// ---- ResolvePostChunkNodes -------------------------------------------------

func TestResolvePostChunkNodes_WithExtractor(t *testing.T) {
	nodes, err := ResolvePostChunkNodes(dslFromJSON(t, chainDSLWithExtractor))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("len(nodes) = %d, want 2, got %+v", len(nodes), nodes)
	}
	if nodes[0].Name != "Extractor" || nodes[1].Name != "Tokenizer" {
		t.Fatalf("node order = [%s,%s], want [Extractor,Tokenizer]", nodes[0].Name, nodes[1].Name)
	}
	if _, ok := nodes[0].Params["keywords"]; !ok {
		t.Fatalf("extractor params lost: %+v", nodes[0].Params)
	}
}

func TestResolvePostChunkNodes_SkipsCompiler(t *testing.T) {
	nodes, err := ResolvePostChunkNodes(dslFromJSON(t, chainDSLWithCompiler))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Name != "Tokenizer" {
		t.Fatalf("nodes = %+v, want only Tokenizer (Compiler must be skipped)", nodes)
	}
}

func TestResolvePostChunkNodes_NoExtractor(t *testing.T) {
	nodes, err := ResolvePostChunkNodes(dslFromJSON(t, chainDSLNoExtractor))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Name != "Tokenizer" {
		t.Fatalf("nodes = %+v, want only Tokenizer", nodes)
	}
}

func TestResolvePostChunkNodes_EmptyDSL_Fails(t *testing.T) {
	_, err := ResolvePostChunkNodes(entity.JSONMap{})
	if err == nil {
		t.Fatalf("empty DSL must fail, got nil error")
	}
}

func TestResolvePostChunkNodes_NoTokenizer_Fails(t *testing.T) {
	dsl := dslFromJSON(t, `{"components":{
    "GeneralChunker:c":{"upstream":[],"downstream":[],"obj":{"component_name":"GeneralChunker","params":{}}}
  }}`)
	if _, err := ResolvePostChunkNodes(dsl); err == nil {
		t.Fatalf("DSL without Tokenizer must fail")
	}
}

// ---- projection / merge ----------------------------------------------------

func TestProjectEngineRowToChunk(t *testing.T) {
	row := map[string]any{
		"id":                  "c1",
		"content_with_weight": "the body",
		"important_kwd":       []interface{}{"foo", "bar"},
		"question_kwd":        []string{"q1", "q2"},
		"summary":             "a summary",
		"extra":               map[string]any{"annotation": "preserved"},
	}
	got := ProjectEngineRowToChunk(row)
	if got["text"] != "the body" {
		t.Fatalf("text = %v, want 'the body'", got["text"])
	}
	if kws, _ := got["keywords"].([]string); !slices.Equal(kws, []string{"foo", "bar"}) {
		t.Fatalf("keywords = %v, want [foo bar]", got["keywords"])
	}
	if qs, _ := got["questions"].([]string); !slices.Equal(qs, []string{"q1", "q2"}) {
		t.Fatalf("questions = %v, want [q1 q2]", got["questions"])
	}
	if got["summary"] != "a summary" {
		t.Fatalf("summary = %v", got["summary"])
	}
	if got["extra"].(map[string]any)["annotation"] != "preserved" {
		t.Fatalf("extra = %v, want %v", got["extra"], row["extra"])
	}
	// must not mutate source
	if _, exists := row["text"]; exists {
		t.Fatalf("source row was mutated")
	}
}

func TestMergeChunkIntoEngineRow_Whitelist(t *testing.T) {
	original := map[string]any{
		"id":                  "c1",
		"doc_id":              "d1",
		"kb_id":               "kb1",
		"chunk_order_int":     7,
		"position_int":        []interface{}{1, 2},
		"available_int":       1,
		"content_with_weight": "old body",
	}
	processed := map[string]any{
		"id":              "evil-id",
		"chunk_order_int": 0,
		"available_int":   0,
		"text":            "new body",
		"content_ltks":    "new tokens",
		"content_sm_ltks": "new fine tokens",
		"q_4_vec":         []float64{1, 2, 3, 4},
		"important_kwd":   []string{"k1"},
		"important_tks":   "k1 tokens",
	}
	got := MergeChunkIntoEngineRow(original, processed)
	// derived fields applied
	if got["content_with_weight"] != "new body" {
		t.Fatalf("content_with_weight = %v, want new body", got["content_with_weight"])
	}
	if got["content_ltks"] != "new tokens" || got["content_sm_ltks"] != "new fine tokens" {
		t.Fatalf("token columns missing: %+v", got)
	}
	if got["important_tks"] != "k1 tokens" {
		t.Fatalf("important_tks missing: %+v", got)
	}
	if _, ok := got["q_4_vec"]; !ok {
		t.Fatalf("vector field missing: %+v", got)
	}
	// engine-only fields preserved (adversarial: processed tried to overwrite)
	if got["id"] != "c1" || got["chunk_order_int"] != 7 || got["available_int"] != 1 {
		t.Fatalf("engine fields overwritten: id=%v order=%v avail=%v", got["id"], got["chunk_order_int"], got["available_int"])
	}
	if got["doc_id"] != "d1" || got["kb_id"] != "kb1" {
		t.Fatalf("scope fields lost: %+v", got)
	}
	if _, ok := got["position_int"]; !ok {
		t.Fatalf("position_int lost: %+v", got)
	}
}

// ---- RunPostChunkNodes: order + data dependency ---------------------------

func TestRunPostChunkNodes_ExtractorFeedsTokenizer(t *testing.T) {
	var seen []string
	factory := func(name string, _ map[string]any) (runtime.Component, error) {
		if name != "Tokenizer" {
			return nil, fmt.Errorf("unexpected component %q", name)
		}
		return &recordingComponent{name: name, seen: &seen, invoke: func(in map[string]any) (map[string]any, error) {
			chunks := chunkMapsFromInputs(t, in)
			if chunks[0]["summary"] != "LLM_SUMMARY" {
				return nil, fmt.Errorf("tokenizer did not see extractor output: %v", chunks[0]["summary"])
			}
			chunks[0]["content_ltks"] = "tokens:LLM_SUMMARY"
			return map[string]any{"chunks": chunks, "output_format": "chunks"}, nil
		}}, nil
	}
	direct := directStubWith(&seen, func(ck map[string]any) { ck["summary"] = "LLM_SUMMARY" })
	rows := []map[string]any{{
		"id": "c1", "content_with_weight": "body", "chunk_order_int": 3,
	}}
	out, err := runPostChunkNodes(context.Background(), nil, PostChunkRequest{
		DSL: dslFromJSON(t, chainDSLWithExtractor), TenantID: "t1", DatasetID: "kb1", DocName: "doc.pdf", Language: "English",
	}, rows, factory, direct)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(seen) != 2 || seen[0] != "Extractor" || seen[1] != "Tokenizer" {
		t.Fatalf("call order = %v, want [Extractor Tokenizer]", seen)
	}
	if len(out) != 1 || out[0]["content_ltks"] != "tokens:LLM_SUMMARY" {
		t.Fatalf("output = %+v", out)
	}
	if out[0]["chunk_order_int"] != 3 {
		t.Fatalf("chunk_order_int overwritten: %+v", out[0])
	}
}

func TestRunPostChunkNodes_NoExtractor_SkipsIt(t *testing.T) {
	var seen []string
	factory := func(name string, _ map[string]any) (runtime.Component, error) {
		if name != "Tokenizer" {
			return nil, fmt.Errorf("extractor must not be constructed, got %q", name)
		}
		return &recordingComponent{name: name, seen: &seen, invoke: func(in map[string]any) (map[string]any, error) {
			chunks := chunkMapsFromInputs(t, in)
			chunks[0]["content_ltks"] = "ok"
			return map[string]any{"chunks": chunks}, nil
		}}, nil
	}
	direct := directStubWith(&seen, nil)
	out, err := runPostChunkNodes(context.Background(), nil, PostChunkRequest{
		DSL: dslFromJSON(t, chainDSLNoExtractor), TenantID: "t1", DatasetID: "kb1", DocName: "d", Language: "English",
	}, []map[string]any{{"id": "c1", "content_with_weight": "b"}}, factory, direct)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(seen) != 1 || seen[0] != "Tokenizer" {
		t.Fatalf("calls = %v", seen)
	}
	if out[0]["content_ltks"] != "ok" {
		t.Fatalf("output = %+v", out)
	}
}

func TestRunPostChunkNodes_ComponentError_Propagates(t *testing.T) {
	want := errors.New("LLM down")
	factory := func(name string, _ map[string]any) (runtime.Component, error) {
		return &recordingComponent{name: name, seen: &[]string{}, invoke: func(map[string]any) (map[string]any, error) {
			return nil, want
		}}, nil
	}
	direct := func(context.Context, component.PostChunkDirectRequest) (map[string]any, error) {
		return nil, want
	}
	_, err := runPostChunkNodes(context.Background(), nil, PostChunkRequest{
		DSL: dslFromJSON(t, chainDSLWithExtractor), TenantID: "t1", DatasetID: "kb1", DocName: "d", Language: "English",
	}, []map[string]any{{"id": "c1", "content_with_weight": "b"}}, factory, direct)
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func TestRunPostChunkNodes_EmptyRows_NoInvoke(t *testing.T) {
	calls := 0
	factory := func(name string, _ map[string]any) (runtime.Component, error) {
		return &recordingComponent{name: name, seen: &[]string{}, invoke: func(map[string]any) (map[string]any, error) {
			calls++
			return map[string]any{"chunks": []map[string]any{}}, nil
		}}, nil
	}
	direct := directStubWith(&[]string{}, nil)
	out, err := runPostChunkNodes(context.Background(), nil, PostChunkRequest{
		DSL: dslFromJSON(t, chainDSLWithExtractor), TenantID: "t1", DatasetID: "kb1", DocName: "d", Language: "English",
	}, nil, factory, direct)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(out) != 0 || calls != 0 {
		t.Fatalf("out=%v calls=%d, want empty and no invocations", out, calls)
	}
}

// TestResolvePostChunkNodes_CompilerDownstreamWins is the adversarial fixture
// for the Compiler-skip + deterministic-order finding: the tokenizer wired
// behind the compiler must be the one chosen, NOT an unrelated decoy tokenizer
// that only a map-iteration fallback would find.
func TestResolvePostChunkNodes_CompilerDownstreamWins(t *testing.T) {
	dsl := dslFromJSON(t, `{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Compiler:k"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Compiler:k": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:correct"], "obj": {"component_name": "Compiler", "params": {}}},
	    "Tokenizer:correct": {"upstream": ["Compiler:k"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {"fields": ["summary"]}}},
	    "Tokenizer:decoy": {"upstream": [], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {"fields": ["decoy"]}}}
	  }
	}`)
	nodes, err := ResolvePostChunkNodes(dsl)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("nodes = %+v, want 1", nodes)
	}
	fields, ok := nodes[0].Params["fields"].([]any)
	if !ok || len(fields) == 0 || fields[0] != "summary" {
		t.Fatalf("chosen tokenizer params = %+v, want the compiler-downstream one (fields=summary)", nodes[0].Params)
	}
}

// TestResolvePostChunkNodes_ExtractorBeforeTokenizer is the adversarial
// fixture for node ordering: even if the chunker's Downstream lists the
// Tokenizer first, the Extractor must be emitted before it so generated
// keywords reach the Tokenizer.
func TestResolvePostChunkNodes_ExtractorBeforeTokenizer(t *testing.T) {
	dsl := dslFromJSON(t, `{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Tokenizer:t", "Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Tokenizer:t": {"upstream": ["GeneralChunker:c"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}},
	    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {}}}
	  }
	}`)
	nodes, err := ResolvePostChunkNodes(dsl)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("nodes = %+v, want 2", nodes)
	}
	if nodes[0].Name != "Extractor" || nodes[1].Name != "Tokenizer" {
		t.Fatalf("order = [%s %s], want [Extractor Tokenizer]", nodes[0].Name, nodes[1].Name)
	}
}

// TestResolvePostChunkNodes_UnconnectedTokenizerIgnored verifies the
// map-iteration fallback is gone: a Tokenizer not reachable from the chunker
// must not be run.
func TestResolvePostChunkNodes_UnconnectedTokenizerIgnored(t *testing.T) {
	dsl := dslFromJSON(t, `{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": [], "obj": {"component_name": "Extractor", "params": {}}},
	    "Tokenizer:orphan": {"upstream": [], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
	  }
	}`)
	if _, err := ResolvePostChunkNodes(dsl); err == nil {
		t.Fatal("unreachable Tokenizer must not be run via fallback; expected error")
	}
}

// TestResolvePostChunkNodes_DeterministicOrder pins that node emission follows
// the DSL's authored downstream order, not Go map iteration. A graph with
// several extractors/tokenizers must yield a stable sequence; otherwise edits
// can produce different derived fields across runs.
func TestResolvePostChunkNodes_DeterministicOrder(t *testing.T) {
	dsl := dslFromJSON(t, `{
	  "components": {
	    "GeneralChunker:c": {"upstream": [], "downstream": ["Extractor:e1", "Tokenizer:t1"], "obj": {"component_name": "GeneralChunker", "params": {}}},
	    "Extractor:e1": {"upstream": ["GeneralChunker:c"], "downstream": ["Extractor:e2"], "obj": {"component_name": "Extractor", "params": {}}},
	    "Extractor:e2": {"upstream": ["Extractor:e1"], "downstream": ["Tokenizer:t1"], "obj": {"component_name": "Extractor", "params": {}}},
	    "Tokenizer:t1": {"upstream": ["Extractor:e2"], "downstream": ["Tokenizer:t2"], "obj": {"component_name": "Tokenizer", "params": {}}},
	    "Tokenizer:t2": {"upstream": ["Tokenizer:t1"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {}}}
	  }
	}`)
	// The first run establishes the authored order.
	first, err := ResolvePostChunkNodes(dsl)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	var got []string
	for _, n := range first {
		got = append(got, n.ID)
	}
	want := []string{"Extractor:e1", "Extractor:e2", "Tokenizer:t1", "Tokenizer:t2"}
	if len(got) != len(want) {
		t.Fatalf("nodes = %v, want %v", got, want)
	}
	for i, id := range want {
		if got[i] != id {
			t.Fatalf("node %d = %s, want %s", i, got[i], id)
		}
	}
	// Repeat resolution many times; the sequence must never change.
	for i := 0; i < 50; i++ {
		again, err := ResolvePostChunkNodes(dsl)
		if err != nil {
			t.Fatal(err)
		}
		for j := range again {
			if again[j].ID != first[j].ID {
				t.Fatalf("run %d node %d = %s, want %s (nondeterministic map order)", i, j, again[j].ID, first[j].ID)
			}
		}
	}
}

func TestProjectImageDescriptionForEdit(t *testing.T) {
	row := ProjectEngineRowToChunk(map[string]any{"extra": map[string]any{"source_image_id": "kb-1-x"}, "content_with_weight": "a description"})
	if entity.SourceImageID(row) != "kb-1-x" {
		t.Fatalf("edit lost image identity: %v", row)
	}
}
