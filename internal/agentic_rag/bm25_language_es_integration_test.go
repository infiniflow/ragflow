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

//go:build integration

package agentic_rag

import (
	"context"
	"slices"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/service/nlp"
	"ragflow/internal/tokenizer"
)

// Adding an English dataset must not make a folded word disappear from
// the index that already matched it in a single-dataset search.
func TestBm25AdapterMixedLanguages_ES(t *testing.T) {
	if common.GetEnv(common.EnvESTest) != "1" {
		t.Skip("set ES_TEST=1 to run against Elasticsearch")
	}
	ctx := bm25LanguageContext(t)
	if err := tokenizer.Init(&tokenizer.PoolConfig{DictPath: common.ResourceDir(), MinSize: 1, MaxSize: 2}); err != nil {
		t.Fatal(err)
	}
	defer tokenizer.Close()
	eng, err := elasticsearch.NewEngine(ctx, esIntegrationConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	tenant := "agentic_bm25_" + common.GenerateUUID()
	index := corpusIndexPrefix + tenant
	defer func() {
		if err := eng.DropChunkStore(context.Background(), index, ""); err != nil {
			t.Error(err)
		}
	}()
	fixtures := []struct{ id, language, word string }{
		{"en", "English", "mineralizer"},
		{"cs", "Czech", "příliš"},
		{"sk", "Slovak", "škola"},
		{"de", "German", "Häuser"},
		{"fr", "French", "équipes"},
	}
	var ids []string
	tenants := map[string]string{}
	for _, f := range fixtures {
		ids = append(ids, f.id)
		tenants[f.id] = tenant
		tok := tokenizer.New(f.language)
		coarse, err := tok.Tokenize(f.word)
		if err != nil {
			t.Fatal(err)
		}
		fine, err := tok.FineGrainedTokenize(coarse)
		if err != nil {
			t.Fatal(err)
		}
		chunk := map[string]any{"id": "chunk-" + f.id, "doc_id": "doc-" + f.id, "available_int": 1,
			"content_with_weight": f.word, "content_ltks": coarse, "content_sm_ltks": fine}
		if failures, err := eng.InsertChunks(ctx, []map[string]any{chunk}, index, f.id, f.language); err != nil || len(failures) > 0 {
			t.Fatalf("insert %s: %v, %v", f.id, failures, err)
		}
	}

	ctx = WithDatasetTenants(ctx, tenants)
	adapter := NewBm25Adapter(eng)
	adapter.SetQueryBuilder(nlp.NewQueryBuilder())
	reversed := slices.Clone(ids)
	slices.Reverse(reversed)
	for _, f := range fixtures {
		for _, scope := range [][]string{{f.id}, ids, reversed} {
			hits, err := adapter.SearchBm25(ctx, runtime.Bm25Request{Queries: []string{f.word}, DatasetIDs: scope, TopN: 1})
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) != 1 || hits[0].DatasetID != f.id {
				t.Errorf("query %q over %v: got %v, want dataset %s", f.word, scope, hits, f.id)
			}
		}
	}
}
