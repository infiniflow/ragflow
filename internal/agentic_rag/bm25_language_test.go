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

package agentic_rag

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
)

// Use the real dataset lookup and pin the tenant map as the agent does.
func bm25LanguageContext(t *testing.T) context.Context {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	prev := dao.DB
	dao.DB = db
	t.Cleanup(func() {
		dao.DB = prev
		sqlDB.Close()
	})
	if err := db.Exec("CREATE TABLE knowledgebase (id TEXT PRIMARY KEY, language TEXT, status TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO knowledgebase VALUES
  ('cs2','Czech','1'), ('cs','Czech','1'), ('en','English','1'), ('sk','Slovak','1'),
 ('de','German','1'), ('fr','French','1')`).Error; err != nil {
		t.Fatal(err)
	}
	return WithDatasetTenants(t.Context(), map[string]string{"en": "owner", "cs": "team", "cs2": "team", "sk": "team"})
}

type bm25FoldingTokenizer struct{}

func (bm25FoldingTokenizer) Question(text, _ string, _ float64, language string) (*enginetypes.MatchTextExpr, []string) {
	if strings.EqualFold(language, "Czech") {
		text = strings.ReplaceAll(text, "příliš", "prilis")
	}
	return &enginetypes.MatchTextExpr{MatchingText: text, TopN: 100}, nil
}

type bm25LanguageEngine struct {
	*grepFakeEngine
	backend  string
	requests []*enginetypes.SearchRequest
	results  func(*enginetypes.SearchRequest) ([]map[string]any, error)
}

func (e *bm25LanguageEngine) GetType() string { return e.backend }
func (e *bm25LanguageEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.requests = append(e.requests, req)
	rows, err := e.results(req)
	if err != nil {
		return nil, err
	}
	return &enginetypes.SearchResult{Chunks: rows}, nil
}

func TestBm25AdapterMixedLanguageRecall(t *testing.T) {
	ctx := bm25LanguageContext(t)
	for _, backend := range []string{"elasticsearch", "opensearch"} {
		t.Run(backend, func(t *testing.T) {
			eng := &bm25LanguageEngine{backend: backend}
			eng.results = func(req *enginetypes.SearchRequest) ([]map[string]any, error) {
				expr := req.MatchExprs[0].(*enginetypes.MatchTextExpr)
				docs, _ := req.Filter["doc_id"].([]string)
				if expr.TopN != 3 || req.Limit != 3 || req.Filter["available_int"] != 1 ||
					req.Filter["must_not"] == nil || !slices.Equal(docs, []string{"doc"}) {
					t.Errorf("lost limits or filters: %+v", req)
				}
				if slices.Contains(req.KbIDs, "cs") {
					if !slices.Equal(req.KbIDs, []string{"cs", "cs2"}) || !slices.Equal(req.IndexNames, []string{"ragflow_team"}) {
						t.Errorf("Czech scope = %v %v", req.KbIDs, req.IndexNames)
					}
					if expr.MatchingText == "prilis" {
						return []map[string]any{{"id": "hit", "content_with_weight": "příliš", "kb_id": "cs", "doc_id": "doc", "_score": 1.0}}, nil
					}
				} else if !slices.Equal(req.KbIDs, []string{"en"}) || !slices.Equal(req.IndexNames, []string{"ragflow_owner"}) ||
					expr.MatchingText != "příliš" {
					t.Errorf("unexpected English request: %+v, %q", req, expr.MatchingText)
				}
				return nil, nil
			}
			adapter := NewBm25Adapter(eng)
			adapter.SetQueryBuilder(bm25FoldingTokenizer{})
			for _, ids := range [][]string{{"en", "cs", "cs2"}, {"cs", "cs2", "en"}} {
				eng.requests = nil
				got, err := adapter.SearchBm25(ctx, runtime.Bm25Request{Queries: []string{"příliš"}, DatasetIDs: ids, DocScope: []string{"doc"}, TopN: 3})
				if err != nil || len(got) != 1 || got[0].DatasetID != "cs" || len(eng.requests) != 2 {
					t.Errorf("language scopes %v: got %v from %d searches, err=%v", ids, got, len(eng.requests), err)
				}
			}
		})
	}
}

func TestBm25AdapterMixedLanguageTopN(t *testing.T) {
	ctx := bm25LanguageContext(t)
	eng := &bm25LanguageEngine{backend: "elasticsearch"}
	row := func(id string, score float64) map[string]any {
		return map[string]any{"id": id, "content_with_weight": "prose", "_score": score}
	}
	eng.results = func(req *enginetypes.SearchRequest) ([]map[string]any, error) {
		switch req.MatchExprs[0].(*enginetypes.MatchTextExpr).MatchingText {
		case "prilis":
			return []map[string]any{row("best", 9), row("second-tie", 5)}, nil
		case "příliš":
			return []map[string]any{row("first-tie", 5), row("low", 1)}, nil
		case "common":
			return []map[string]any{row("best", 12), row("other", 11)}, nil
		}
		return nil, errors.New("unexpected expression")
	}
	adapter := NewBm25Adapter(eng)
	adapter.SetQueryBuilder(bm25FoldingTokenizer{})
	got, err := adapter.SearchBm25(ctx, runtime.Bm25Request{Queries: []string{"příliš", "common"}, DatasetIDs: []string{"en", "cs"}, TopN: 2})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, chunk := range got {
		ids = append(ids, chunk.ID)
	}
	if !slices.Equal(ids, []string{"best", "first-tie", "other"}) || got[0].Score != 9 {
		t.Errorf("got %v, want per-query top two with first occurrence retained", got)
	}
	// "common" tokenizes identically and needs just one engine call.
	if len(eng.requests) != 3 || !slices.Equal(eng.requests[2].KbIDs, []string{"en", "cs"}) {
		t.Errorf("got %d requests, want two language scopes then one combined search", len(eng.requests))
	}
}

func TestBm25AdapterMixedLanguageBoundaries(t *testing.T) {
	ctx := bm25LanguageContext(t)
	req := runtime.Bm25Request{DatasetIDs: []string{"en", "cs"}, Queries: []string{"příliš"}}
	t.Run("native analyzer keeps one search", func(t *testing.T) {
		eng := &bm25LanguageEngine{backend: "infinity", results: func(*enginetypes.SearchRequest) ([]map[string]any, error) { return nil, nil }}
		adapter := NewBm25Adapter(eng)
		adapter.SetQueryBuilder(bm25FoldingTokenizer{})
		if _, err := adapter.SearchBm25(ctx, req); err != nil {
			t.Fatal(err)
		}
		if len(eng.requests) != 1 || !slices.Equal(eng.requests[0].KbIDs, req.DatasetIDs) {
			t.Fatalf("unexpected native scopes: %+v", eng.requests)
		}
	})
	t.Run("unresolved tenant", func(t *testing.T) {
		pinned := WithDatasetTenants(ctx, map[string]string{"cs": "team"})
		eng := &bm25LanguageEngine{backend: "elasticsearch", results: func(*enginetypes.SearchRequest) ([]map[string]any, error) { return nil, nil }}
		adapter := NewBm25Adapter(eng)
		adapter.SetQueryBuilder(bm25FoldingTokenizer{})
		if _, err := adapter.SearchBm25(pinned, req); err != nil {
			t.Fatal(err)
		}
		if len(eng.requests) != 1 || !slices.Equal(eng.requests[0].KbIDs, []string{"cs"}) {
			t.Fatalf("unexpected scopes: %+v", eng.requests)
		}
	})
	t.Run("cancel after first search", func(t *testing.T) {
		run, cancel := context.WithCancel(ctx)
		defer cancel()
		eng := &bm25LanguageEngine{backend: "elasticsearch", results: func(*enginetypes.SearchRequest) ([]map[string]any, error) {
			cancel()
			return nil, nil
		}}
		adapter := NewBm25Adapter(eng)
		adapter.SetQueryBuilder(bm25FoldingTokenizer{})
		if _, err := adapter.SearchBm25(run, req); !errors.Is(err, context.Canceled) || len(eng.requests) != 1 {
			t.Fatalf("searches=%d err=%v", len(eng.requests), err)
		}
	})
}
