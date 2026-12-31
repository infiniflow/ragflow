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

package engine

import (
	"context"
	"fmt"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"

	"gorm.io/gorm"
)

type stubDocEngine struct {
	name      string
	created   []string
	searches  int
	lastKbIDs []string
}

func (s *stubDocEngine) CreateChunkStore(_ context.Context, _, datasetID string, _ int, _, _ string) error {
	s.created = append(s.created, datasetID)
	return nil
}
func (s *stubDocEngine) InsertChunks(context.Context, []map[string]interface{}, string, string, string) ([]string, error) {
	return nil, nil
}
func (s *stubDocEngine) UpdateChunks(context.Context, map[string]interface{}, map[string]interface{}, string, string) error {
	return nil
}
func (s *stubDocEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	return 0, nil
}
func (s *stubDocEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	s.searches++
	if req != nil {
		s.lastKbIDs = append([]string(nil), req.KbIDs...)
	}
	chunk := map[string]interface{}{
		"engine":              s.name,
		"_score":              1.0,
		"id":                  "chunk-1",
		"content_with_weight": s.name,
		"q_2_vec":             []float64{0.2, 0.8},
	}
	return &types.SearchResult{Chunks: []map[string]interface{}{chunk}, Total: 1}, nil
}
func (s *stubDocEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) DropChunkStore(context.Context, string, string) error { return nil }
func (s *stubDocEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return false, nil
}
func (s *stubDocEngine) CreateMetadataStore(context.Context, string) error { return nil }
func (s *stubDocEngine) InsertMetadata(context.Context, []map[string]interface{}, string) ([]string, error) {
	return nil, nil
}
func (s *stubDocEngine) UpdateMetadata(context.Context, string, string, map[string]interface{}, string) error {
	return nil
}
func (s *stubDocEngine) DeleteMetadata(context.Context, map[string]interface{}, string) (int64, error) {
	return 0, nil
}
func (s *stubDocEngine) DeleteMetadataKeys(context.Context, string, string, []string, string) error {
	return nil
}
func (s *stubDocEngine) DropMetadataStore(context.Context, string) error { return nil }
func (s *stubDocEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	return false, nil
}

type metadataEngine struct {
	stubDocEngine
	creates int
	exists  int
}

func (s *metadataEngine) CreateMetadataStore(context.Context, string) error {
	s.creates++
	return nil
}

func (s *metadataEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	s.exists++
	return true, nil
}

func TestRoutingEngineTenantMetadataStoreStaysOnPrimary(t *testing.T) {
	primary := &metadataEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &metadataEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := NewRoutingEngine(primary, map[string]DocEngine{"ictihat": grouped}, nil)
	if err := routing.CreateMetadataStore(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	ok, err := routing.MetadataStoreExists(context.Background(), "t")
	if err != nil || !ok {
		t.Fatalf("primary metadata store = %v, %v", ok, err)
	}
	if primary.creates != 1 || primary.exists != 1 || grouped.creates != 0 || grouped.exists != 0 {
		t.Fatalf("metadata calls primary=%d/%d group=%d/%d", primary.creates, primary.exists, grouped.creates, grouped.exists)
	}
}
func (s *stubDocEngine) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{}, nil
}
func (s *stubDocEngine) IndexDocument(context.Context, string, string, interface{}) error { return nil }
func (s *stubDocEngine) DeleteDocument(context.Context, string, string) error             { return nil }
func (s *stubDocEngine) BulkIndex(context.Context, string, []interface{}) (interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) GetFields([]map[string]interface{}, []string) map[string]map[string]interface{} {
	return nil
}
func (s *stubDocEngine) GetAggregation([]map[string]interface{}, string) []map[string]interface{} {
	return nil
}
func (s *stubDocEngine) GetHighlight([]map[string]interface{}, []string, string) map[string]string {
	return nil
}
func (s *stubDocEngine) RunSQL(context.Context, string, string) ([]map[string]interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) GetChunkIDs([]map[string]interface{}) []string { return nil }
func (s *stubDocEngine) KNNScores(context.Context, []map[string]interface{}, []float64, int) (map[string]interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) GetScores(map[string]interface{}) map[string]float64 { return nil }
func (s *stubDocEngine) Ping(context.Context) error                          { return nil }
func (s *stubDocEngine) Close() error                                        { return nil }
func (s *stubDocEngine) GetType() string                                     { return s.name }
func (s *stubDocEngine) SupportsPageRank() bool                              { return false }
func (s *stubDocEngine) FilterDocIdsByMetaPushdown(context.Context, *gorm.DB, []string, []map[string]interface{}, string) []string {
	return nil
}

func ictihatLookup(_ context.Context, datasetID string) (string, error) {
	if datasetID == "kb-ictihat" {
		return "ictihat", nil
	}
	return "", nil
}

func groupedRouting(primary, grouped DocEngine) *RoutingEngine {
	return NewRoutingEngine(primary, map[string]DocEngine{"ictihat": grouped}, ictihatLookup)
}

func assertSearchEngine(t *testing.T, routing *RoutingEngine, req *types.SearchRequest, engineName string) {
	t.Helper()
	result, err := routing.Search(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Chunks) != 1 || result.Chunks[0]["engine"] != engineName {
		t.Fatalf("search = %+v", result.Chunks)
	}
}

func TestRoutingEngineUsesDatasetGroup(t *testing.T) {
	primary := &stubDocEngine{name: "primary"}
	grouped := &stubDocEngine{name: "ictihat"}
	routing := groupedRouting(primary, grouped)

	if err := routing.CreateChunkStore(context.Background(), "ragflow_t", "kb-user", 8, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	if err := routing.CreateChunkStore(context.Background(), "ragflow_t", "kb-ictihat", 8, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	if len(primary.created) != 1 || primary.created[0] != "kb-user" {
		t.Fatalf("primary created = %v", primary.created)
	}
	if len(grouped.created) != 1 || grouped.created[0] != "kb-ictihat" {
		t.Fatalf("group created = %v", grouped.created)
	}

	assertSearchEngine(t, routing, &types.SearchRequest{KbIDs: []string{"kb-ictihat"}, Limit: 10}, "ictihat")
}

type stubMetaEngine struct {
	stubDocEngine
	pages [][]map[string]interface{}
}

func (s *stubMetaEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	if req.Offset >= len(s.pages) {
		return &types.SearchMetadataResult{}, nil
	}
	page := s.pages[req.Offset]
	return &types.SearchMetadataResult{MetadataRecords: page, Total: int64(len(s.pages))}, nil
}

func TestRoutingEngineWalkMetadataFallsBackWithoutNativeWalker(t *testing.T) {
	primary := &stubMetaEngine{
		stubDocEngine: stubDocEngine{name: "infinity"},
		pages:         [][]map[string]interface{}{{{"id": "doc-1"}}},
	}
	routing := NewRoutingEngine(primary, nil, nil)
	var got []map[string]interface{}
	if err := routing.WalkMetadata(context.Background(), "tenant-a", []string{"kb-1"}, func(rows []map[string]interface{}) error {
		got = append(got, rows...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["id"] != "doc-1" {
		t.Fatalf("metadata walk = %+v", got)
	}
}

type stubRegexpEngine struct {
	stubDocEngine
	chunks []map[string]interface{}
	kbIDs  []string
}

func (s *stubRegexpEngine) SearchByRegexp(_ context.Context, req *types.RegexpSearchRequest) (*types.SearchResult, error) {
	s.kbIDs = append([]string{}, req.KbIDs...)
	return &types.SearchResult{Chunks: s.chunks, Total: int64(len(s.chunks))}, nil
}

func TestRoutingEngineRegexpLookupFailureDoesNotUnscope(t *testing.T) {
	primary := &stubRegexpEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	routing := NewRoutingEngine(primary, nil, func(context.Context, string) (string, error) {
		return "", fmt.Errorf("lookup failed")
	})
	if _, err := routing.SearchByRegexp(context.Background(), &types.RegexpSearchRequest{KbIDs: []string{"kb-1"}}); err == nil {
		t.Fatal("expected lookup failure")
	}
	if primary.kbIDs != nil {
		t.Fatalf("regexp search ran with kbIDs=%v", primary.kbIDs)
	}
}

func TestRoutingEngineRegexpCapsMergedResults(t *testing.T) {
	primaryChunks := make([]map[string]interface{}, 30)
	groupChunks := make([]map[string]interface{}, 30)
	for i := 0; i < 30; i++ {
		primaryChunks[i] = map[string]interface{}{"id": i, "_score": 1.0}
		groupChunks[i] = map[string]interface{}{"id": i + 30, "_score": 1.0}
	}
	primary := &stubRegexpEngine{stubDocEngine: stubDocEngine{name: "primary"}, chunks: primaryChunks}
	grouped := &stubRegexpEngine{stubDocEngine: stubDocEngine{name: "ictihat"}, chunks: groupChunks}
	routing := groupedRouting(primary, grouped)
	result, err := routing.SearchByRegexp(context.Background(), &types.RegexpSearchRequest{KbIDs: []string{"kb-user", "kb-ictihat"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Chunks) != 30 {
		t.Fatalf("merged regexp hits = %d, want 30", len(result.Chunks))
	}
	if result.Total != 60 {
		t.Fatalf("merged regexp total = %d, want 60", result.Total)
	}
}

type pingEngine struct {
	stubDocEngine
	pings int
}

func (s *pingEngine) Ping(context.Context) error {
	s.pings++
	return nil
}

func TestRoutingEnginePingUsesPrimaryOnly(t *testing.T) {
	primary := &pingEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &pingEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := NewRoutingEngine(primary, map[string]DocEngine{"ictihat": grouped}, nil)
	if err := routing.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if primary.pings != 1 || grouped.pings != 0 {
		t.Fatalf("pings primary=%d group=%d", primary.pings, grouped.pings)
	}
}

type refreshEngine struct {
	stubDocEngine
	refreshes int
	err       error
}

func (s *refreshEngine) RefreshChunkIndex(context.Context, string) error {
	s.refreshes++
	return s.err
}

func (s *refreshEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	return s.err == nil, s.err
}

func TestRefreshDatasetChunkIndexUsesOnlyDatasetEngine(t *testing.T) {
	primary := &refreshEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &refreshEngine{stubDocEngine: stubDocEngine{name: "ictihat"}, err: fmt.Errorf("offline")}
	routing := groupedRouting(primary, grouped)
	if err := RefreshDatasetChunkIndex(context.Background(), routing, "ragflow_t", "kb-user"); err != nil {
		t.Fatal(err)
	}
	if primary.refreshes != 1 || grouped.refreshes != 0 {
		t.Fatalf("refreshes primary=%d group=%d", primary.refreshes, grouped.refreshes)
	}
	impl, err := ForDataset(context.Background(), routing, "kb-user")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := impl.MetadataStoreExists(context.Background(), "t"); err != nil || !ok {
		t.Fatalf("dataset metadata store = %v, %v", ok, err)
	}
	if err := RefreshDatasetChunkIndex(context.Background(), routing, "ragflow_t", "kb-ictihat"); err == nil {
		t.Fatal("expected the dataset engine's refresh error")
	}
}

func TestRoutingEngineContextPlacementIsScoped(t *testing.T) {
	primary := &stubDocEngine{name: "primary"}
	grouped := &stubDocEngine{name: "ictihat"}
	routing := NewRoutingEngine(primary, map[string]DocEngine{"ictihat": grouped}, func(context.Context, string) (string, error) {
		return "", nil
	})
	cleanup := common.WithDatasetPlacement(context.Background(), "kb-1", "ictihat")
	if err := routing.CreateChunkStore(cleanup, "ragflow_t", "kb-1", 8, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	if err := routing.CreateChunkStore(context.Background(), "ragflow_t", "kb-1", 8, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	if len(grouped.created) != 1 || len(primary.created) != 1 {
		t.Fatalf("created primary=%v group=%v", primary.created, grouped.created)
	}
	result, err := routing.Search(cleanup, &types.SearchRequest{KbIDs: []string{"kb-1"}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Chunks) != 1 || result.Chunks[0]["engine"] != "ictihat" {
		t.Fatalf("cleanup search = %+v", result.Chunks)
	}
}

func TestRoutingEngineResolvesPlacementsOnce(t *testing.T) {
	primary := &stubRegexpEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &stubRegexpEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := NewRoutingEngine(primary, map[string]DocEngine{"ictihat": grouped}, nil)
	lookups := 0
	routing.SetBatchLookup(func(context.Context, []string) (map[string]string, error) {
		lookups++
		return map[string]string{"kb-ictihat": "ictihat"}, nil
	})
	if _, err := routing.SearchByRegexp(context.Background(), &types.RegexpSearchRequest{KbIDs: []string{"kb-user", "kb-ictihat"}}); err != nil {
		t.Fatal(err)
	}
	if lookups != 1 {
		t.Fatalf("lookups = %d, want 1", lookups)
	}
	if len(primary.kbIDs) != 1 || primary.kbIDs[0] != "kb-user" || len(grouped.kbIDs) != 1 || grouped.kbIDs[0] != "kb-ictihat" {
		t.Fatalf("scoped kbIDs primary=%v group=%v", primary.kbIDs, grouped.kbIDs)
	}
}

type scopedEngine struct {
	stubDocEngine
	searched []string
	fetched  []string
}

func (s *scopedEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	s.searched = append([]string{}, req.KbIDs...)
	return &types.SearchResult{}, nil
}

func (s *scopedEngine) GetChunk(_ context.Context, _, _ string, datasetIDs []string) (interface{}, error) {
	s.fetched = append([]string{}, datasetIDs...)
	return nil, nil
}

func TestRoutingEngineScopesSearchAndGetChunk(t *testing.T) {
	primary := &scopedEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &scopedEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := groupedRouting(primary, grouped)
	kbIDs := []string{"kb-user", "kb-ictihat"}
	if _, err := routing.Search(context.Background(), &types.SearchRequest{KbIDs: kbIDs, Limit: 10}); err != nil {
		t.Fatal(err)
	}
	_, _ = routing.GetChunk(context.Background(), "ragflow_t", "chunk-1", kbIDs)
	for name, got := range map[string][]string{"primary search": primary.searched, "primary get": primary.fetched} {
		if len(got) != 1 || got[0] != "kb-user" {
			t.Fatalf("%s kbIDs = %v", name, got)
		}
	}
	for name, got := range map[string][]string{"group search": grouped.searched, "group get": grouped.fetched} {
		if len(got) != 1 || got[0] != "kb-ictihat" {
			t.Fatalf("%s kbIDs = %v", name, got)
		}
	}
}

type crossEngine struct {
	stubDocEngine
	searches  int
	searchErr error
	sql       []string
	knnChunks []string
}

func (s *crossEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	s.searches++
	if s.searchErr != nil {
		return nil, s.searchErr
	}
	return &types.SearchResult{}, nil
}

func (s *crossEngine) RunSQL(_ context.Context, sqlText, _ string) ([]map[string]interface{}, error) {
	s.sql = append(s.sql, sqlText)
	return []map[string]interface{}{{"engine": s.name}}, nil
}

func (s *crossEngine) KNNScores(_ context.Context, chunks []map[string]interface{}, _ []float64, _ int) (map[string]interface{}, error) {
	hits := []map[string]interface{}{}
	for _, chunk := range chunks {
		id := chunk["_id"].(string)
		s.knnChunks = append(s.knnChunks, id)
		hits = append(hits, map[string]interface{}{"_id": id, "_score": 0.5})
	}
	return map[string]interface{}{"hits": map[string]interface{}{"hits": hits}}, nil
}

func (s *crossEngine) GetScores(result map[string]interface{}) map[string]float64 {
	scores := map[string]float64{}
	if result == nil {
		return scores
	}
	for _, hit := range result["hits"].(map[string]interface{})["hits"].([]map[string]interface{}) {
		scores[hit["_id"].(string)] = hit["_score"].(float64)
	}
	return scores
}

func newCrossRouting(primary, grouped *crossEngine) *RoutingEngine {
	return groupedRouting(primary, grouped)
}

func TestRoutingEngineUnscopedSearchStaysOnPrimary(t *testing.T) {
	primary := &crossEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &crossEngine{stubDocEngine: stubDocEngine{name: "ictihat"}, searchErr: fmt.Errorf("unreachable")}
	routing := newCrossRouting(primary, grouped)
	if _, err := routing.Search(context.Background(), &types.SearchRequest{IndexNames: []string{"memory_t"}, Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if primary.searches != 1 || grouped.searches != 0 {
		t.Fatalf("searches primary=%d group=%d", primary.searches, grouped.searches)
	}
}

func TestRoutingEngineUnscopedDatasetSearchFansOut(t *testing.T) {
	primary := &crossEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &crossEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := newCrossRouting(primary, grouped)
	if _, err := routing.Search(context.Background(), &types.SearchRequest{IndexNames: []string{"ragflow_t"}, Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if primary.searches != 1 || grouped.searches != 1 {
		t.Fatalf("searches primary=%d group=%d", primary.searches, grouped.searches)
	}
}

func TestRoutingEngineCrossEngineSearchDefaultLimit(t *testing.T) {
	primary := &limitEngine{stubDocEngine: stubDocEngine{name: "primary"}, hits: 30}
	grouped := &limitEngine{stubDocEngine: stubDocEngine{name: "ictihat"}, hits: 30}
	routing := groupedRouting(primary, grouped)
	result, err := routing.Search(context.Background(), &types.SearchRequest{
		IndexNames: []string{"ragflow_t"},
		KbIDs:      []string{"kb-user", "kb-ictihat"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Chunks) != 30 {
		t.Fatalf("merged chunks = %d, want 30", len(result.Chunks))
	}
}

type limitEngine struct {
	stubDocEngine
	hits int
}

func (s *limitEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	n := s.hits
	if req != nil && req.Limit > 0 && req.Limit < n {
		n = req.Limit
	}
	chunks := make([]map[string]interface{}, n)
	for i := range chunks {
		chunks[i] = map[string]interface{}{"engine": s.name, "id": fmt.Sprintf("%s-%d", s.name, i)}
	}
	return &types.SearchResult{Chunks: chunks, Total: int64(n)}, nil
}

func TestRoutingEngineKNNScoresUseOwningEngine(t *testing.T) {
	primary := &crossEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &crossEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := newCrossRouting(primary, grouped)
	chunks := []map[string]interface{}{
		{"_id": "c-user", "kb_id": "kb-user"},
		{"_id": "c-ictihat", "kb_id": "kb-ictihat"},
	}
	result, err := routing.KNNScores(context.Background(), chunks, []float64{0.1}, 2)
	if err != nil {
		t.Fatal(err)
	}
	scores := routing.GetScores(result)
	if scores["c-user"] != 0.5 || scores["c-ictihat"] != 0.5 {
		t.Fatalf("scores = %v", scores)
	}
	if len(primary.knnChunks) != 1 || primary.knnChunks[0] != "c-user" || len(grouped.knnChunks) != 1 || grouped.knnChunks[0] != "c-ictihat" {
		t.Fatalf("knn chunks primary=%v group=%v", primary.knnChunks, grouped.knnChunks)
	}
}

func TestRoutingEngineRunSQLRejectsCrossGroupScope(t *testing.T) {
	primary := &crossEngine{stubDocEngine: stubDocEngine{name: "primary"}}
	grouped := &crossEngine{stubDocEngine: stubDocEngine{name: "ictihat"}}
	routing := newCrossRouting(primary, grouped)
	rows, err := routing.RunSQL(context.Background(), "SELECT count(*) FROM ragflow_t WHERE (kb_id = 'kb-ictihat')", "json")
	if err != nil || len(rows) != 1 || rows[0]["engine"] != "ictihat" {
		t.Fatalf("grouped SQL = %v, %v", rows, err)
	}
	if _, err := routing.RunSQL(context.Background(), "SELECT count(*) FROM ragflow_t WHERE (kb_id = 'kb-user' OR kb_id = 'kb-ictihat')", "json"); err == nil {
		t.Fatal("expected cross-group SQL to be rejected")
	}
	if _, err := routing.RunSQL(context.Background(), "SELECT count(*) FROM ragflow_t", "json"); err == nil {
		t.Fatal("expected unscoped SQL to be rejected")
	}
}

type sqlScopeEngine struct {
	stubDocEngine
}

func (sqlScopeEngine) ScopeChatSQL(query string, _ map[string][]string) (string, bool) {
	return query + " scoped", true
}

func TestChatSQLScoperSeesThroughRouting(t *testing.T) {
	routing := NewRoutingEngine(&sqlScopeEngine{stubDocEngine{name: "opengauss"}}, nil, nil)
	scoper, ok := ChatSQLScoper(routing)
	if !ok {
		t.Fatal("routing wrapper hid the primary SQL scoper")
	}
	if sql, ok := scoper.ScopeChatSQL("SELECT 1", nil); !ok || sql != "SELECT 1 scoped" {
		t.Fatalf("scoped SQL = %q, %v", sql, ok)
	}
	if _, ok := ChatSQLScoper(NewRoutingEngine(&stubDocEngine{name: "elasticsearch"}, nil, nil)); ok {
		t.Fatal("engine without a SQL scoper reported one")
	}
}

func TestRoutingEngineDatasetReaderRequestsReachGroup(t *testing.T) {
	primary := &stubDocEngine{name: "primary"}
	grouped := &stubDocEngine{name: "ictihat"}
	routing := groupedRouting(primary, grouped)

	assertSearchEngine(t, routing, &types.SearchRequest{
		IndexNames: []string{"ragflow_t"},
		KbIDs:      []string{"kb-ictihat"},
		Filter:     map[string]interface{}{"id": []string{"chunk-1"}},
		Limit:      1,
	}, "ictihat")
	if primary.searches != 0 || grouped.searches != 1 {
		t.Fatalf("structure search primary=%d group=%d", primary.searches, grouped.searches)
	}

	primary.searches, grouped.searches = 0, 0
	assertSearchEngine(t, routing, &types.SearchRequest{
		IndexNames:   []string{"ragflow_t"},
		KbIDs:        []string{"kb-ictihat"},
		SelectFields: []string{"id", "q_2_vec"},
		Filter:       map[string]interface{}{"id": []string{"chunk-1"}},
		Limit:        1,
	}, "ictihat")
	if primary.searches != 0 || grouped.searches != 1 || len(grouped.lastKbIDs) != 1 || grouped.lastKbIDs[0] != "kb-ictihat" {
		t.Fatalf("hydration search primary=%d group=%d kbIDs=%v", primary.searches, grouped.searches, grouped.lastKbIDs)
	}
}
