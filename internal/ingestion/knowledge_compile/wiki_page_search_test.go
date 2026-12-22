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
	"errors"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/nlp"
	"ragflow/internal/service/wikisearch"
)

// The writer and the tool must agree on the searchable fields. The engine
// records the actual insert and search requests; it does not score the rows.
func TestMergedWikiPageLexicalSearch(t *testing.T) {
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	const title = "海洋研究中心"
	const body = "# 海洋研究中心\n\n深海探测设备的研制单位。"
	page := kccommon.Product{
		Variant: kccommon.VariantWiki, Content: body,
		Meta: map[string]any{
			"kind": "page", "page_type": "entity", "slug": "ocean", "title": title,
			"source_chunk_ids": []string{"chunk-a"}, "source_doc_ids": []string{"doc-a"},
		},
	}
	section := kccommon.Product{Variant: kccommon.VariantWiki, Content: "section",
		Meta: map[string]any{"kind": "section", "title": "Section"}}

	// A wiki product with no explicit kind also defaults to a page.
	other := kccommon.Product{Variant: kccommon.VariantWiki, Content: "激光光谱分析",
		Meta: map[string]any{"title": "光学实验室", "slug": "lab"}}

	for _, backend := range []string{"elasticsearch", "opensearch"} {
		t.Run(backend, func(t *testing.T) {
			ctx := t.Context()
			eng := &fakeEngine{engineType: backend}
			var resolved []string
			w := engineWriter{eng: eng, resolveLanguage: func(_ context.Context, kb string) (string, error) {
				resolved = append(resolved, kb)
				return "Chinese", nil
			}}
			if err := w.WriteMerged(ctx, "tenant", "kb", []kccommon.Product{page, section, other}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(resolved, []string{"kb"}) {
				t.Errorf("resolved languages for %v, want [kb]", resolved)
			}
			if len(eng.insertedChunks) != 3 {
				t.Fatalf("inserted %d rows", len(eng.insertedChunks))
			}
			row := eng.insertedChunks[0]
			if row["title_kwd"] != title || row["content_with_weight"] != body || row["slug_kwd"] != "entity/ocean" ||
				!reflect.DeepEqual(row["source_chunk_ids"], []string{"chunk-a"}) || !reflect.DeepEqual(row["source_doc_ids"], []string{"doc-a"}) {
				t.Fatalf("page or source references changed: %+v", row)
			}
			for _, field := range []string{"title_tks", "title_sm_tks", "content_ltks", "content_sm_ltks"} {
				for _, i := range []int{0, 2} {
					if value, _ := eng.insertedChunks[i][field].(string); strings.TrimSpace(value) == "" {
						t.Errorf("page %d missing %s", i, field)
					}
				}
				if _, ok := eng.insertedChunks[1][field]; ok {
					t.Errorf("section acquired %s", field)
				}
			}
			svc := wikisearch.NewEngineService(eng)
			if _, err := svc.QueryPages(ctx, "tenant", []string{"kb"}, title, "  深海探测  ", 7); err != nil {
				t.Fatal(err)
			}
			req := eng.lastSearchReq
			if req == nil || len(req.MatchExprs) != 1 || req.Limit != 7 ||
				!reflect.DeepEqual(req.KbIDs, []string{"kb"}) || !reflect.DeepEqual(req.IndexNames, []string{"ragflow_tenant"}) ||
				req.Filter["type_kwd"] != "wiki_page" || req.Filter["available_int"] != 1 {
				t.Fatalf("unexpected search scope: %+v", req)
			}
			match, ok := req.MatchExprs[0].(*types.MatchTextExpr)
			if !ok {
				t.Fatalf("match expression %T", req.MatchExprs[0])
			}
			want, _ := nlp.GetQueryBuilder().Question(title+" 深海探测", "", 0, "")
			if want == nil || match.MatchingText != want.MatchingText || match.TopN != 7 || !reflect.DeepEqual(match.ExtraOptions, want.ExtraOptions) {
				t.Errorf("wiki match = %+v, want BM25 expression %+v with topN 7", match, want)
			}
			if !reflect.DeepEqual(match.Fields, []string{"title_tks^5", "title_sm_tks^2", "content_ltks^2", "content_sm_ltks"}) {
				t.Errorf("wiki fields = %v", match.Fields)
			}
			eng.lastSearchReq = nil
			if _, err := svc.QueryPages(ctx, "tenant", []string{"kb"}, "???", "", 7); err != nil || eng.lastSearchReq != nil {
				t.Errorf("query without terms reached the engine: err=%v request=%+v", err, eng.lastSearchReq)
			}
		})
	}
}

func TestMergedWikiPageLanguageFailureBeforeInsert(t *testing.T) {
	lookupErr := errors.New("language unavailable")
	eng := &fakeEngine{engineType: "elasticsearch"}
	w := engineWriter{eng: eng, resolveLanguage: func(context.Context, string) (string, error) { return "", lookupErr }}
	page := kccommon.Product{Variant: kccommon.VariantWiki, Content: "Page without explicit kind", Meta: map[string]any{"title": "Alpha"}}
	if err := w.WriteMerged(t.Context(), "tenant", "kb", []kccommon.Product{page}); !errors.Is(err, lookupErr) || len(eng.insertedChunks) != 0 {
		t.Fatalf("language failure: err=%v inserts=%d", err, len(eng.insertedChunks))
	}
}

func TestMergedWikiPageNativeAnalysis(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng, resolveLanguage: func(context.Context, string) (string, error) {
		return "", errors.New("unexpected language lookup")
	}}
	page := kccommon.Product{Variant: kccommon.VariantWiki, Content: "深海探测", Meta: map[string]any{"title": "海洋研究中心"}}
	if err := w.WriteMerged(t.Context(), "tenant", "kb", []kccommon.Product{page}); err != nil {
		t.Fatal(err)
	}
	if _, ok := eng.insertedChunks[0]["content_ltks"]; ok {
		t.Fatal("native analyzer received pre-tokenized content")
	}
	svc := wikisearch.NewEngineService(eng)
	if _, err := svc.QueryPages(t.Context(), "tenant", []string{"kb"}, "海洋研究中心", "深海探测", 0); err != nil {
		t.Fatal(err)
	}
	match := eng.lastSearchReq.MatchExprs[0].(*types.MatchTextExpr)
	if match.MatchingText != "海洋研究中心 深海探测" || match.TopN != 12 ||
		!reflect.DeepEqual(match.Fields, []string{"content_with_weight^2", "title_tks^5", "content_ltks"}) {
		t.Fatalf("native query changed: %+v", match)
	}
}
