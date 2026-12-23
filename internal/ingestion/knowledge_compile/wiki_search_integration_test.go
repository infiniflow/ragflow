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
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/agent/tool"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/opensearch"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/server/config"
	"ragflow/internal/service/datasetartifact"
	"ragflow/internal/service/nlp"
	"ragflow/internal/service/wikisearch"
	"ragflow/internal/testutil"
	"ragflow/internal/tokenizer"
)

// TestMergedWikiPageLexicalSearch exercises the actual merged-page writer,
// Elasticsearch mapping, and wiki_query's engine-backed search service.
func TestMergedWikiPageLexicalSearch(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("set ES_TEST=1 and ES_HOST to run Elasticsearch integration test")
	}
	common.InitLogger("error", common.FileOutput{}, "")
	es, err := elasticsearch.NewEngine(t.Context(), config.ElasticsearchConfig{
		Hosts: os.Getenv("ES_HOST"), Username: os.Getenv("ES_USERNAME"), Password: os.Getenv("ES_PASSWORD"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = es.Close() })
	testMergedWikiPageLexicalSearch(t, es)
}

func TestMergedWikiPageLexicalSearchOpenSearch(t *testing.T) {
	if os.Getenv("OS_TEST") != "1" {
		t.Skip("set OS_TEST=1 and OS_HOST to run OpenSearch integration test")
	}
	common.InitLogger("error", common.FileOutput{}, "")
	osEngine, err := opensearch.NewEngine(t.Context(), config.OpenSearchConfig{
		Hosts: os.Getenv("OS_HOST"), Username: os.Getenv("OS_USERNAME"), Password: os.Getenv("OS_PASSWORD"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = osEngine.Close() })
	testMergedWikiPageLexicalSearch(t, osEngine)
}

func testMergedWikiPageLexicalSearch(t *testing.T, docEngine engine.DocEngine) {
	t.Helper()
	if !tokenizer.IsInitialized() {
		if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tokenizer.Close)
	}
	if err := nlp.InitQueryBuilderFromTokenizer(common.ResourceDir()); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	svc := wikisearch.NewEngineService(docEngine)
	previousService := wikisearch.GetService()
	wikisearch.SetService(svc)
	t.Cleanup(func() { wikisearch.SetService(previousService) })
	wikiTool := tool.NewWikiQueryTool()
	tenant := "wiki_lexical_test_" + common.GenerateUUID()
	index := "ragflow_" + tenant
	t.Cleanup(func() {
		if err := docEngine.DropChunkStore(context.Background(), index, ""); err != nil {
			t.Errorf("drop test index: %v", err)
		}
	})

	for _, tc := range []struct {
		language, title, body, bodyQuery string
	}{
		{"Chinese", "星桥研究中心", "## 海洋观测\n2025年部署深海观测设备，并建立数据校验流程。", "深海观测设备"},
		{"English", "Starbridge Research Centre", "## Deployment\nThe team installed underwater temperature sensors in 2025.", "temperature sensors"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			kb := "wiki-" + tc.language
			if err := db.Create(&entity.Knowledgebase{ID: kb, TenantID: tenant, Name: kb, Language: &tc.language}).Error; err != nil {
				t.Fatal(err)
			}
			writer := engineWriter{eng: docEngine, db: db}
			product := kccommon.Product{Variant: kccommon.VariantWiki, Content: tc.body, Meta: map[string]any{
				"kind": "page", "slug": "starbridge", "page_type": "entity", "title": tc.title,
				"source_doc_ids": []string{"source-doc"}, "source_chunk_ids": []string{"source-chunk"},
			}}
			if err := writer.WriteMerged(ctx, tenant, kb, []kccommon.Product{product}); err != nil {
				t.Fatal(err)
			}
			id := datasetLevelID(tenant, kb, product)
			raw, err := docEngine.GetChunk(ctx, index, id, []string{kb})
			if err != nil {
				t.Fatal(err)
			}
			row, ok := raw.(map[string]interface{})
			if !ok {
				t.Fatalf("GetChunk returned %T, want a persisted merged page", raw)
			}
			if row["title_kwd"] != tc.title || row["content_with_weight"] != tc.body ||
				!reflect.DeepEqual(kccommon.MetaStringSlice(row, "source_doc_ids"), []string{"source-doc"}) ||
				!reflect.DeepEqual(kccommon.MetaStringSlice(row, "source_chunk_ids"), []string{"source-chunk"}) {
				t.Fatalf("merged content or provenance changed: %#v", row)
			}
			tok := tokenizer.New(tc.language)
			for _, pair := range []struct{ text, coarseField, fineField string }{
				{tc.title, "title_tks", "title_sm_tks"}, {tc.body, "content_ltks", "content_sm_ltks"},
			} {
				coarse, err := tok.Tokenize(pair.text)
				if err != nil || coarse == "" {
					t.Fatalf("tokenize %q: %q, %v", pair.text, coarse, err)
				}
				fine, err := tok.FineGrainedTokenize(coarse)
				if err != nil || fine == "" {
					t.Fatalf("fine tokenize %q: %q, %v", coarse, fine, err)
				}
				if row[pair.coarseField] != coarse || row[pair.fineField] != fine {
					t.Errorf("merged page lexical fields %s=%#v, %s=%#v; want %q, %q", pair.coarseField, row[pair.coarseField], pair.fineField, row[pair.fineField], coarse, fine)
				}
			}
			if !svc.AvailableFor(ctx, tenant, []string{kb}) {
				t.Fatal("merged page unavailable")
			}

			// Make matches that the existing Wiki page and dataset filters must exclude.
			tokens, err := tok.Tokenize(tc.title + " " + tc.bodyQuery)
			if err != nil {
				t.Fatal(err)
			}
			for _, decoy := range []struct {
				id, dataset, role string
				available         int
			}{
				{"source-chunk", kb, "", 1},
				{"hidden-page", kb, "wiki_page", 0},
				{"section", kb, "wiki_section", 1},
				{"other-dataset", kb + "-other", "wiki_page", 1},
			} {
				chunk := map[string]interface{}{
					"id": decoy.id, "doc_id": "source-doc", "type_kwd": decoy.role, "available_int": decoy.available,
					"content_with_weight": tc.title + " " + tc.bodyQuery, "title_tks": tokens, "content_ltks": tokens,
				}
				if _, err := docEngine.InsertChunks(ctx, []map[string]interface{}{chunk}, index, decoy.dataset, tc.language); err != nil {
					t.Fatal(err)
				}
			}
			state := agentruntime.NewCanvasState("wiki-lexical-search", "wiki-lexical-search")
			state.Sys["tenant_id"] = tenant
			state.Sys["dataset_id"] = kb
			toolCtx := agentruntime.WithState(ctx, state)
			for _, query := range []string{tc.title, tc.bodyQuery} {
				args, err := json.Marshal(map[string]string{"query": query})
				if err != nil {
					t.Fatal(err)
				}
				output, err := wikiTool.InvokableRun(toolCtx, string(args))
				if err != nil {
					t.Fatal(err)
				}
				var result wikisearch.SearchResult
				if err := json.Unmarshal([]byte(output), &result); err != nil {
					t.Fatal(err)
				}
				if len(result.Chunks) != 1 {
					t.Errorf("wiki_query(%q): got %d pages, want 1", query, len(result.Chunks))
					continue
				}
				page := result.Chunks[0]
				if page["chunk_id"] != id || page["content_with_weight"] != tc.body || page["dataset_id"] != kb ||
					!reflect.DeepEqual(kccommon.MetaStringSlice(page, "source_chunk_ids"), []string{"source-chunk"}) {
					t.Errorf("wiki_query(%q): wrong page or source references: %#v", query, page)
				}
				t.Logf("wiki_query(%q): %d matching page", query, len(result.Chunks))
			}
			backfill, err := svc.BackfillChunks(ctx, tenant, []string{kb}, []string{"source-chunk"})
			if err != nil || len(backfill) != 1 || backfill[0]["doc_id"] != "source-doc" {
				t.Errorf("source backfill: %#v, %v", backfill, err)
			}
			if tc.language == "English" {
				artifacts := datasetartifact.NewWithEngine(docEngine)
				const newTitle = "Volcanic Observatory"
				const newBody = "Basalt samples were catalogued."
				if _, err := artifacts.UpdateWikiPage(ctx, tenant, kb, "entity", "starbridge", newBody, newTitle, nil); err != nil {
					t.Fatal(err)
				}
				assertQueries := func(expected, missing string) {
					t.Helper()
					got, err := svc.QueryPages(ctx, tenant, []string{kb}, expected, "", 10)
					if err != nil || len(got.Chunks) != 1 || got.Chunks[0]["chunk_id"] != id {
						t.Errorf("updated page query %q: %#v, %v", expected, got, err)
					}
					got, err = svc.QueryPages(ctx, tenant, []string{kb}, missing, "", 10)
					if err != nil || len(got.Chunks) != 0 {
						t.Errorf("stale term %q still matches: %#v, %v", missing, got, err)
					}
				}
				assertQueries(newTitle, tc.title)
				assertQueries("Basalt samples", tc.bodyQuery)
				snapshot := map[string]interface{}{"title_kwd": tc.title, "content_with_weight": tc.body,
					"source_doc_ids": []string{"source-doc"}, "source_chunk_ids": []string{"source-chunk"}}
				if _, err := artifacts.RestoreWikiPage(ctx, tenant, kb, datasetartifact.WikiPageIdentity{PageType: "entity", Slug: "starbridge"}, id, snapshot, nil); err != nil {
					t.Fatal(err)
				}
				assertQueries(tc.title, newTitle)
				assertQueries(tc.bodyQuery, "Basalt samples")
				if !t.Failed() {
					t.Log("page edit and version restore refreshed title/body lexical fields")
				}

				linkedBody := tc.body + " [Related topic](artifact/" + kb + "/entity/obsolete)"
				if _, err := artifacts.UpdateWikiPage(ctx, tenant, kb, "entity", "starbridge", linkedBody, "", []string{"entity/obsolete"}); err != nil {
					t.Fatal(err)
				}
				if err := writer.removeMergedWikiLinksToPages(ctx, tenant, kb, []kccommon.Product{{Meta: map[string]any{"slug": "entity/obsolete"}}}); err != nil {
					t.Fatal(err)
				}
				cleanBody := tc.body + " Related topic"
				cleanRaw, err := docEngine.GetChunk(ctx, index, id, []string{kb})
				if err != nil {
					t.Fatal(err)
				}
				cleanRow, ok := cleanRaw.(map[string]interface{})
				if !ok || cleanRow["content_with_weight"] != cleanBody {
					t.Fatalf("link removal did not rewrite page: %#v", cleanRaw)
				}
				coarse, err := tok.Tokenize(cleanBody)
				if err != nil || cleanRow["content_ltks"] != coarse {
					t.Errorf("link removal left stale body tokens: %#v, want %q (err=%v)", cleanRow["content_ltks"], coarse, err)
				}
				if !t.Failed() {
					t.Log("link removal refreshed body lexical fields")
				}
			}
		})
	}
	t.Run("legacy_partial_writes", func(t *testing.T) {
		testLegacyWikiPartialWrites(t, docEngine, db, tenant)
	})
	t.Run("legacy_backlink_retry", func(t *testing.T) {
		testLegacyWikiBacklinkRetry(t, docEngine, tenant)
	})
}
