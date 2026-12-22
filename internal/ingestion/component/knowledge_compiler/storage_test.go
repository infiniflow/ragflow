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

package knowledge_compiler

import (
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/schema"
)

func TestProductsToChunkDocsCanonicalKinds(t *testing.T) {
	for _, test := range []struct {
		kind    string
		variant common.Variant
		want    string
	}{
		{"knowledge_graph", common.VariantStructure, "graph"},
		{"graph", common.VariantStructure, "graph"},
		{"mind_map", common.VariantMindmap, "mind_map"},
		{"mindmap", common.VariantMindmap, "mind_map"},
		{"page_index", common.VariantStructure, "page_index"},
		{"tree", common.VariantTree, "tree"},
		{"wiki", common.VariantWiki, "wiki"},
	} {
		t.Run(test.kind, func(t *testing.T) {
			docs, err := productsToChunkDocs([]common.Product{{ID: "row", Kind: test.kind, Variant: test.variant, Content: "summary",
				Meta: map[string]any{"compile_kwd": "list", "kind": "entity", "page_type": "concept"}}}, "")
			if err != nil {
				t.Fatal(err)
			}
			row := docs[0].ToMap()
			if row["compile_kwd"] != test.want {
				t.Fatalf("compile_kwd = %v, want %s", row["compile_kwd"], test.want)
			}
			for _, field := range []string{"compilation_template_kind_kwd", "page_type_kwd"} {
				if _, exists := row[field]; exists {
					t.Fatalf("retired field %s was written", field)
				}
			}
			if test.variant == common.VariantStructure {
				if _, exists := row["extra"]; exists {
					t.Fatalf("compiler must not write extra: %#v", row["extra"])
				}
			}
			if test.variant == common.VariantWiki && (row["type_kwd"] != "wiki_entity" || row["entity_type_kwd"] != "concept") {
				t.Fatalf("wiki role/category = %v/%v", row["type_kwd"], row["entity_type_kwd"])
			}
		})
	}
}

func TestProductsToChunkDocsEmitsPrecomputedVectorProvenanceOnlyWhenComplete(t *testing.T) {
	complete := common.Product{
		ID:            "p1",
		Kind:          "wiki",
		Variant:       common.VariantWiki,
		Content:       "compiled wiki page",
		Vector:        []float32{0.1, 0.2, 0.3},
		EmbeddedModel: "nomic-embed-text@Ollama",
		EmbeddedText:  "compiled wiki page",
	}
	incomplete := common.Product{
		ID:      "p2",
		Kind:    "mind_map",
		Variant: common.VariantMindmap,
		Content: "mind map node",
		Vector:  []float32{0.4, 0.5, 0.6},
	}

	docs, err := productsToChunkDocs([]common.Product{complete, incomplete}, "English")
	if err != nil {
		t.Fatalf("productsToChunkDocs: %v", err)
	}
	row0 := docs[0].ToMap()
	if row0[schema.PrecomputedVectorModelKey] != "nomic-embed-text@Ollama" {
		t.Fatalf("model provenance = %v, want nomic-embed-text@Ollama", row0[schema.PrecomputedVectorModelKey])
	}
	if row0[schema.PrecomputedVectorTextKey] != "compiled wiki page" {
		t.Fatalf("text provenance = %v, want compiled wiki page", row0[schema.PrecomputedVectorTextKey])
	}
	row1 := docs[1].ToMap()
	if _, exists := row1[schema.PrecomputedVectorModelKey]; exists {
		t.Fatalf("incomplete provenance should not emit %s", schema.PrecomputedVectorModelKey)
	}
	if _, exists := row1[schema.PrecomputedVectorTextKey]; exists {
		t.Fatalf("incomplete provenance should not emit %s", schema.PrecomputedVectorTextKey)
	}
}
