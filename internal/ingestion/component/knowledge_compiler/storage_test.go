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
