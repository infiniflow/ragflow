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
	"encoding/json"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

func TestImageConfigSave(t *testing.T) {
	dsl, err := LoadBuiltinDSL("naive")
	if err != nil {
		t.Fatal(err)
	}
	const chunker = "GeneralChunker:SixApplesFall"
	cfg, err := BuildParserConfig([]byte(dsl), nil)
	if err != nil || cfg[chunker].(map[string]any)[schema.ImageStrategyKey] != schema.ImageStandard {
		t.Fatalf("default config = %#v, %v", cfg, err)
	}
	override := map[string]any{chunker: map[string]any{schema.ImageStrategyKey: schema.ImageReferences}}
	cfg, err = BuildParserConfig([]byte(dsl), override)
	if err != nil || cfg[chunker].(map[string]any)[schema.ImageStrategyKey] != schema.ImageReferences {
		t.Fatalf("saved config = %#v, %v", cfg, err)
	}
	override[chunker] = map[string]any{schema.ImageStrategyKey: "unknown"}
	if _, err := BuildParserConfig([]byte(dsl), override); err == nil {
		t.Fatal("accepted an unknown chunk image strategy")
	}
}

func TestImageTemplateScope(t *testing.T) {
	for _, name := range []string{"general", "summary", "enriched", "book", "paper", "laws", "outline", "manual", "qa", "one", "presentation", "email", "audio", "picture", "table"} {
		t.Run(name, func(t *testing.T) {
			dsl, err := LoadBuiltinDSL(name)
			if err != nil {
				t.Fatal(err)
			}
			var data map[string]any
			if err := json.Unmarshal([]byte(dsl), &data); err != nil {
				t.Fatal(err)
			}
			want := name != "email" && name != "audio" && name != "picture"
			for id := range data["components"].(map[string]any) {
				if !strings.Contains(id, "Chunker:") {
					continue
				}
				raw := map[string]any{id: map[string]any{schema.ImageStrategyKey: schema.ImageReferences}}
				cfg, err := BuildParserConfig([]byte(dsl), raw)
				if (err == nil) != want {
					t.Fatalf("support %v, got %v", want, err)
				}
				if want && cfg[id].(map[string]any)[schema.ImageStrategyKey] != schema.ImageReferences {
					t.Error("lost override")
				}
				for _, n := range data["graph"].(map[string]any)["nodes"].([]any) {
					node := n.(map[string]any)
					if node["id"] != id {
						continue
					}
					form, _ := node["data"].(map[string]any)["form"].(map[string]any)
					if (form[schema.ImageStrategyKey] == schema.ImageStandard) != want {
						t.Errorf("wrong default for %s", id)
					}
				}
			}
		})
	}
}

func TestPlainTextPDFImageStrategy(t *testing.T) {
	dsl := []byte(`{"components":{
		"Parser:p":{"name":"Parser","params":{"pdf":{"parse_method":"Plain Text"}},"downstream":["TokenChunker:c"]},
		"TokenChunker:c":{"name":"TokenChunker","params":{"image_strategy":"references"},"upstream":["Parser:p"]}
	}}`)
	var graph map[string]any
	if err := json.Unmarshal(dsl, &graph); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCanvasOptions(graph, false); err == nil {
		t.Error("published image references for a plain-text PDF parser")
	}
	for _, method := range []string{"plain_text", "Plain Text", "  PLAINtext ", "DeepDOC"} {
		override := map[string]any{"Parser:p": map[string]any{"pdf": map[string]any{"parse_method": method}}}
		if _, err := BuildParserConfig(dsl, override); (err == nil) != (method == "DeepDOC") {
			t.Errorf("unexpected image strategy validation for PDF override %q: %v", method, err)
		}
	}
	standard := map[string]any{"TokenChunker:c": map[string]any{schema.ImageStrategyKey: schema.ImageStandard}}
	if _, err := BuildParserConfig(dsl, standard); err != nil {
		t.Fatalf("standard strategy: %v", err)
	}
	mixed := strings.Replace(string(dsl), `"pdf":`, `"docx":{},"pdf":`, 1)
	if _, err := BuildParserConfig([]byte(mixed), nil); err != nil {
		t.Fatalf("DOCX still supplies images: %v", err)
	}
}

func TestTableImageStrategyRequiresRowPositions(t *testing.T) {
	const dsl = `{"components":{
		"Parser:p":{"obj":{"component_name":"Parser","params":{"spreadsheet":{"parse_method":"DeepDOC"}}},"downstream":["TableChunker:t"]},
		"TableChunker:t":{"obj":{"component_name":"TableChunker","params":{}},"upstream":["Parser:p"]}
	}}`
	cfg := map[string]any{
		"Parser:p":       map[string]any{"spreadsheet": map[string]any{"parse_method": "TCADP Parser"}},
		"TableChunker:t": map[string]any{schema.ImageStrategyKey: schema.ImageReferences},
	}
	if _, err := BuildParserConfig([]byte(dsl), cfg); err == nil || !strings.Contains(err.Error(), "TableChunker:t") {
		t.Fatalf("expected a chunker error for a parser without worksheet positions, got %v", err)
	}
}

func TestImageCanvasOwnership(t *testing.T) {
	const dsl = `{"components":{
		"Parser:p":{"obj":{"component_name":"Parser","params":{"pdf":{"parse_method":"DeepDOC"}}},"downstream":["PageChunker:a"]},
		"PageChunker:a":{"obj":{"component_name":"PageChunker","params":{}},"upstream":["Parser:p"],"downstream":["TokenChunker:b"]},
		"TokenChunker:b":{"obj":{"component_name":"TokenChunker","params":{}},"upstream":["PageChunker:a"],"downstream":[]}
	}}`
	raw := map[string]any{"TokenChunker:b": map[string]any{schema.ImageStrategyKey: schema.ImageReferences}}
	cfg, err := BuildParserConfig([]byte(dsl), raw)
	if err != nil || cfg["TokenChunker:b"].(map[string]any)[schema.ImageStrategyKey] != schema.ImageReferences {
		t.Fatalf("page source lost: %v %v", cfg, err)
	}
	p, err := NewPipelineFromDSL([]byte(dsl), "test")
	if err != nil {
		t.Fatal(err)
	}
	effective := p.componentOverrides(cfg)
	if enabled, err := p.prepareImageNodes(effective); err != nil || !enabled {
		t.Fatalf("expected image references enabled, got %v %v", enabled, err)
	}
	page, _ := effective["PageChunker:a"].(map[string]any)
	if page[schema.ForwardImageSource] != true {
		t.Fatalf("missing intermediate Page passthrough: %v", effective)
	}
	if _, err := BuildParserConfig([]byte(dsl), map[string]any{"PageChunker:a": map[string]any{schema.ForwardImageSource: true}}); err == nil {
		t.Error("accepted a client-defined runtime flag")
	}
	for _, kind := range []string{"OneChunker", "TitleChunker"} {
		if _, err := BuildParserConfig([]byte(strings.ReplaceAll(dsl, "PageChunker", kind)), raw); err == nil {
			t.Errorf("accepted source loss through %s", kind)
		}
	}
	raw["PageChunker:a"] = raw["TokenChunker:b"]
	if _, err := BuildParserConfig([]byte(dsl), raw); err == nil || !strings.Contains(err.Error(), "PageChunker:a") {
		t.Fatalf("bad conflict: %v", err)
	}
}

func TestImageStrategyRoundTrip(t *testing.T) {
	for _, format := range []string{"pdf", "docx", "html", "markdown", "slides", "email"} {
		dsl := []byte(`{"components":{"Parser:p":{"obj":{"component_name":"Parser","params":{"` + format + `":{}}},"downstream":["TokenChunker:c"]},"TokenChunker:c":{"obj":{"component_name":"TokenChunker","params":{}},"upstream":["Parser:p"]}}}`)
		for _, window := range []int{32, 0} {
			for _, strategy := range []string{schema.ImageReferences, schema.ImageStandard} {
				raw := map[string]any{"TokenChunker:c": map[string]any{"table_context_size": 128, "image_context_size": window, schema.ImageStrategyKey: strategy}}
				cfg, err := BuildParserConfig(dsl, raw)
				if format == "email" && strategy == schema.ImageReferences {
					if err == nil {
						t.Error("accepted email references")
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", format, err)
				}
				got := cfg["TokenChunker:c"].(map[string]any)
				if got[schema.ImageStrategyKey] != strategy || got["table_context_size"] != 128 || got["image_context_size"] != window {
					t.Errorf("%s: %#v", format, got)
				}
			}
		}
	}
}

func TestImageDraftAndEffectiveOptions(t *testing.T) {
	const id = "QAChunker:q"
	params := map[string]any{schema.ImageStrategyKey: schema.ImageReferences}
	dsl := map[string]any{"components": map[string]any{id: map[string]any{"name": "QAChunker", "params": params}}}
	if err := ValidateCanvasOptions(dsl, true); err != nil {
		t.Fatalf("disconnected draft: %v", err)
	}
	if ValidateCanvasOptions(dsl, false) == nil {
		t.Error("published disconnected chunker")
	}
	params[schema.ImageStrategyKey] = "unknown"
	if ValidateCanvasOptions(dsl, true) == nil {
		t.Error("invalid flat draft")
	}
	delete(params, schema.ImageStrategyKey)
	params[schema.ForwardImageSource] = true
	if ValidateCanvasOptions(dsl, true) == nil {
		t.Error("runtime flag in draft")
	}
	const graph = `{"components":{"Parser:p":{"name":"Parser","params":{"text&code":{}},"downstream":["QAChunker:q"]},"QAChunker:q":{"name":"QAChunker","params":{},"upstream":["Parser:p"]}}}`
	raw := map[string]any{"Parser:p": map[string]any{"pdf": map[string]any{}}, id: map[string]any{schema.ImageStrategyKey: schema.ImageReferences}}
	if _, err := BuildParserConfig([]byte(graph), raw); err == nil {
		t.Error("accepted an image strategy using a discarded parser override")
	}
	allowed := strings.Replace(graph, "text&code", "pdf", 1)
	cfg, err := BuildParserConfig([]byte(allowed), raw)
	if err != nil || cfg[id].(map[string]any)[schema.ImageStrategyKey] != schema.ImageReferences {
		t.Fatalf("flat config %v: %v", cfg, err)
	}
}
