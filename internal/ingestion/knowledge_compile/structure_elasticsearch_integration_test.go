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

package knowledge_compile

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/server/config"
)

func createStructureTestIndex(t *testing.T, index, kb string) *elasticsearch.Engine {
	t.Helper()
	if common.GetEnv(common.EnvESTest) != "1" || common.GetEnv(common.EnvESHost) == "" {
		t.Skip("set ES_TEST=1 and ES_HOST to run against a test cluster")
	}
	ctx := t.Context()
	eng, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts:    common.GetEnv(common.EnvESHost),
		Username: common.GetEnv(common.EnvESUsername),
		Password: common.GetEnv(common.EnvESPassword),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if exists, err := eng.ChunkStoreExists(ctx, index, kb); err != nil || exists {
		t.Fatal("test index unavailable", err)
	}
	if err := eng.CreateChunkStore(ctx, index, kb, 4, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := eng.DropChunkStore(context.Background(), index, kb); err != nil {
			t.Error(err)
		}
	})
	return eng
}

func checkMergedGraph(t *testing.T, rows []map[string]any, desc string, count int, vector []float32) {
	t.Helper()
	if len(rows) != 3 {
		t.Fatalf("got %d rows", len(rows))
	}
	relations := 0
	for _, r := range rows {
		if structureRowType(r) == "relation" {
			relations++
			if r["prop_kwd"] != "knows" || r["from_type_kwd"] != "Person" || r["to_type_kwd"] != "Company" {
				t.Errorf("lost property or endpoint class: %v", r)
			}
		}
		m, _ := kccommon.MetaInt(r, "mention_count_int")
		v, _ := kccommon.VectorFromChunkMap(r, 4)
		if structureRowPayload(r)["description"] != desc || int(m) != count || !slices.Equal(v, vector) ||
			!slices.Equal(firstStringSlice(r["source_chunk_ids"]), strings.Split(desc, "\n")) {
			t.Errorf("unexpected row %v, want %q %d %v", r, desc, count, vector)
		}
	}
	if relations != 1 {
		t.Fatalf("expected one directed relation, got %d", relations)
	}
}

func TestStructureMergeElasticsearch(t *testing.T) {
	ctx := t.Context()
	tenant := fmt.Sprintf("mergecheck%d", time.Now().UnixNano())
	index, kb := "ragflow_"+tenant, "kbmerge"
	eng := createStructureTestIndex(t, index, kb)
	reader := engineReader{eng: eng}
	writer := engineWriter{eng: eng}
	merge := func(doc, desc string, count int, v []float64) {
		t.Helper()
		rows := []map[string]any{
			{"doc_id": doc, "id": doc + "a", "type_kwd": "entity", "name_kwd": "a", "entity_type_kwd": "Person", "content_with_weight": `{"name":"A","description":"` + desc + `"}`},
			{"doc_id": doc, "id": doc + "b", "type_kwd": "entity", "name_kwd": "b", "entity_type_kwd": "Company", "content_with_weight": `{"name":"B","description":"` + desc + `"}`},
			{"doc_id": doc, "id": doc + "r", "type_kwd": "relation", "from_entity_kwd": "a", "to_entity_kwd": "b", "prop_kwd": "knows", "content_with_weight": `{"from":"a","to":"b","type":"met","description":"` + desc + `"}`},
		}
		for _, r := range rows {
			r["scope_kwd"] = "doc"
			r["compile_kwd"] = "graph"
			r["compilation_template_ids"] = []string{"tpl"}
			r["source_chunk_ids"] = []string{desc}
			r["mention_count_int"] = count
			r["q_4_vec"] = v
			r["available_int"] = 1
		}
		if _, err := eng.InsertChunks(ctx, rows, index, kb, ""); err != nil {
			t.Fatal(err)
		}
		in, err := reader.LoadDocProductsByDocs(ctx, tenant, kb, []string{doc})
		if err != nil || len(in[doc]) != 3 {
			t.Fatalf("loaded %d rows, err %v", len(in[doc]), err)
		}
		if err := writer.MergeStructure(ctx, tenant, kb, in[doc], map[string][]string{doc: {"structure"}}); err != nil {
			t.Fatal(err)
		}
	}
	graphRows := func() []map[string]any {
		t.Helper()
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{index},
			KbIDs:        []string{kb},
			Filter:       map[string]any{"scope_kwd": "dataset", "type_kwd": []string{"entity", "relation"}},
			SelectFields: []string{"content_with_weight", "mention_count_int", "q_*_vec", "source_chunk_ids", "type_kwd", "prop_kwd", "from_type_kwd", "to_type_kwd"},
			Limit:        10,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.Chunks
	}

	merge("doc1", "first", 2, []float64{1, 0, 0, 0})
	merge("doc2", "second", 3, []float64{0, 1, 0, 0})
	checkMergedGraph(t, graphRows(), "first\nsecond", 5, []float32{0.5, 0.5, 0, 0})
	merge("doc1", "first", 2, []float64{1, 0, 0, 0})
	checkMergedGraph(t, graphRows(), "first\nsecond", 5, []float32{0.5, 0.5, 0, 0})
	merge("doc1", "updated", 4, []float64{0, 1, 0, 0})
	checkMergedGraph(t, graphRows(), "updated\nsecond", 7, []float32{0, 1, 0, 0})
	if err := writer.StripMergedSources(ctx, tenant, kb, []string{"doc1"}); err != nil {
		t.Fatal(err)
	}
	checkMergedGraph(t, graphRows(), "updated\nsecond", 7, []float32{0, 1, 0, 0})
	if err := writer.MergeStructure(ctx, tenant, kb, nil, map[string][]string{"doc1": nil}); err != nil {
		t.Fatal(err)
	}
	checkMergedGraph(t, graphRows(), "second", 3, []float32{0, 1, 0, 0})
	if err := writer.StripMergedSources(ctx, tenant, kb, []string{"doc2"}); err != nil {
		t.Fatal(err)
	}
	if rows := graphRows(); len(rows) != 0 {
		t.Fatalf("graph rows still visible after losing the last source: %v", rows)
	}
}
