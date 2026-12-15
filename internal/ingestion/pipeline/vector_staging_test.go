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

package pipeline

import (
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/vectorstage"
)

func TestVectorStagingRequiresSingleTerminalTokenizer(t *testing.T) {
	const end = `"b":{"name":"Tokenizer","upstream":["a"]}`
	for _, tc := range []struct {
		name, nodes string
		want        bool
	}{
		{"terminal", `"a":{"name":"Tokenizer","upstream":["begin"]}`, true},
		{"normalized-name", `"a":{"name":" tOkEnIzEr ","upstream":["begin"]}`, true},
		{"no-tokenizer", `"a":{"name":"Parser","upstream":["begin"]}`, false},
		{"nonterminal", `"a":{"name":"Tokenizer","upstream":["begin"],"downstream":["b"]},"b":{"name":"Other","upstream":["a"]}`, false},
		{"upstream-only-consumer", `"a":{"name":"Tokenizer","upstream":["begin"]},"b":{"name":"Other","upstream":["a"]}`, false},
		{"upstream-only-tokenizer", `"a":{"name":"Chunker","upstream":["begin"]},` + end, false},
		{"different-payload", `"a":{"obj":{"component_name":"Chunker","downstream":["b"]},"upstream":["begin"],"downstream":[]},` + end, false},
		{"missing-upstream", `"a":{"name":"Tokenizer"}`, false},
		{"hidden-branch", `"a":{"name":"Chunker","upstream":["begin"],"downstream":["b"]},` + end + `,"c":{"name":"Other","upstream":["a"]}`, false},
		{"fork-join", `"a":{"name":"Chunker","upstream":["begin"],"downstream":["b","c"]},
			"b":{"name":"Left","upstream":["a"],"downstream":["d"]},"c":{"name":"Right","upstream":["a"],"downstream":["d"]},
			"d":{"name":"Tokenizer","upstream":["b","c"]}`, false},
		{"disconnected", `"a":{"name":"Tokenizer","upstream":["begin"]},"b":{"name":"Other"}`, false},
		{"multiple", `"a":{"name":"Tokenizer ","upstream":["begin"],"downstream":["b"]},` + end, false},
		{"loop", `"a":{"name":"Loop","upstream":["begin"],"downstream":["b"]},` + end, false},
		{"parallel", `"a":{"name":"Parallel","upstream":["begin"],"downstream":["b"]},` + end, false},
		{"compiler", `"a":{"name":" Compiler ","upstream":["begin"],"downstream":["b"]},` + end, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsl := `{"components":{"begin":{"name":"Begin","downstream":["a"]},` + tc.nodes + `}}`
			p, err := NewPipelineFromDSL([]byte(dsl), "task", WithVectorSink(vectorstage.New(nil)))
			if err != nil {
				t.Fatal(err)
			}
			if (p.vectorSink != nil) != tc.want {
				t.Fatalf("want staging=%v", tc.want)
			}
		})
	}
}

func TestVectorStagingBuiltinTemplates(t *testing.T) {
	for id := range builtinParserOrder {
		t.Run(id, func(t *testing.T) {
			dsl, err := LoadBuiltinDSL(id)
			if err != nil {
				t.Fatal(err)
			}
			p, err := NewPipelineFromDSL([]byte(dsl), "task", WithVectorSink(vectorstage.New(nil)))
			if err != nil {
				t.Fatal(err)
			}
			if p.vectorSink == nil {
				t.Fatal("builtin chain did not enable staging")
			}
		})
	}
}

// A sibling can fail while the tokenizer is still running. Check the instance
// wired at compile time, so this test does not depend on goroutine scheduling.
func TestVectorStagingSiblingFailure(t *testing.T) {
	const dsl = `{"components":{
		"begin":{"name":"Begin","downstream":["tok","fail"]},
		"tok":{"name":"Tokenizer","upstream":["begin"]},
		"fail":{"name":"Fail","upstream":["begin"]}
	}}`
	p, err := NewPipelineFromDSL([]byte(dsl), "task", WithVectorSink(vectorstage.New(nil)))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := component.NewTokenizerComponent(nil)
	if err != nil {
		t.Fatal(err)
	}
	p.WithComponentFactory(func(name string, _ map[string]any) (runtime.Component, error) {
		switch name {
		case "Begin":
			return &mockCanvasStage{output: map[string]any{"chunks": []map[string]any{}}}, nil
		case "Tokenizer":
			return tok, nil
		default:
			return &errCanvasStage{}, nil
		}
	})
	if _, err := p.Run(t.Context(), nil, nil); err == nil || !strings.Contains(err.Error(), "intentional") {
		t.Fatalf("expected sibling failure, got %v", err)
	}
	if tok.(*component.TokenizerComponent).VectorSink != nil {
		t.Fatal("concurrent tokenizer has access to the run's staging keys")
	}
}
