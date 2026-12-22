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

package knowledge_compile

import (
	"context"
	"reflect"
	"testing"

	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// fakeReader is a Reader double that returns a canned product set for the
// recoverDocVariantsBatch tests.
type fakeReader struct {
	products []kccommon.Product
	// batchSizes records the doc_id slice length passed to each
	// LoadDocProductsByDocs call, so chunking tests can assert bounded batches.
	batchSizes []int
}

func (f *fakeReader) LoadDocProducts(context.Context, string, string, string) ([]kccommon.Product, error) {
	return f.products, nil
}

func (f *fakeReader) LoadDocProductsByDocs(_ context.Context, _, _ string, docIDs []string) (map[string][]kccommon.Product, error) {
	f.batchSizes = append(f.batchSizes, len(docIDs))
	out := make(map[string][]kccommon.Product, len(docIDs))
	for _, docID := range docIDs {
		out[docID] = nil
	}
	for _, p := range f.products {
		out[p.DocID] = append(out[p.DocID], p)
	}
	return out, nil
}

func (f *fakeReader) SearchSimilar(context.Context, string, string, kccommon.Variant, []float64, int, float64) (kccommon.Product, float64, error) {
	return kccommon.Product{}, 0, nil
}

// TestRecoverDocTypesFromFallbackVariant covers B1a: a product without an
// authoritative kind falls back to its reverse-mapped variant. This is the
// branch the deleted recoverDocTypes wrapper used to exercise; it now lives on
// the shared recoverDocTypesFrom helper used by the rebuild batch path.
func TestRecoverDocTypesFromFallbackVariant(t *testing.T) {
	got, taskTypes, err := recoverDocTypesFrom([]kccommon.Product{
		{DocID: "d1", Variant: kccommon.VariantWiki},
	})
	if err != nil {
		t.Fatalf("recoverDocTypesFrom error: %v", err)
	}
	if len(got) != 1 || got[0] != string(kccommon.VariantWiki) {
		t.Fatalf("recoverDocTypesFrom fallback = %v, want [wiki]", got)
	}
	if !reflect.DeepEqual(taskTypes, []string{kccommon.TaskTypeWiki}) {
		t.Fatalf("recoverDocTypesFrom fallback task types = %v, want [Wiki]", taskTypes)
	}
}

type rebuildGroupEngine struct {
	engine.DocEngine
	request types.ChunkGroupRequest
}

func (e *rebuildGroupEngine) GroupChunks(_ context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	e.request = req
	for _, row := range []map[string]any{
		{"doc_id": "d1", "compile_kwd": "wiki", "type_kwd": "wiki_page"},
		{"doc_id": "d1", "compile_kwd": []any{"wiki"}, "type_kwd": "wiki_section"},
		{"doc_id": "d2", "compile_kwd": "tree", "type_kwd": "nav_doc"},
	} {
		if err := visit(types.ChunkGroup{Fields: row, Count: 2000}); err != nil {
			return err
		}
	}
	return nil
}

func TestRecoverDocVariantsBatchUsesGroupedTypes(t *testing.T) {
	eng := &rebuildGroupEngine{}
	c := &Consumer{reader: engineReader{eng: eng}}
	result, err := c.recoverDocVariantsBatch(t.Context(), "tenant", "kb", []string{"d1", "d2"})
	if err != nil {
		t.Fatal(err)
	}
	if !eng.request.RequireNonEmptyContent ||
		!reflect.DeepEqual(eng.request.Fields, []string{"doc_id", "compile_kwd", "compilation_template_kind_kwd", "type_kwd"}) {
		t.Fatalf("group request = %#v", eng.request)
	}
	if !reflect.DeepEqual(result["d1"].variants, []string{string(kccommon.VariantWiki)}) ||
		!reflect.DeepEqual(result["d1"].taskTypes, []string{kccommon.TaskTypeWiki}) || len(result["d2"].variants) != 0 {
		t.Fatalf("recovered variants = %#v", result)
	}
}
