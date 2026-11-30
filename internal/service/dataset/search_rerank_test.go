package dataset

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	"ragflow/internal/service/nlp"
	"ragflow/internal/tokenizer"
)

func TestSearchDatasetsDefaultRerank(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true") // Allow the loopback test provider.
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	if err := tokenizer.InitCL100KEncoder(); err != nil {
		t.Fatal(err)
	}
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}); err != nil {
		t.Fatal(err)
	}
	const tenantID = "search-owner"
	const defaultID = "11111111111111111111111111111111"
	const overrideID = "22222222222222222222222222222222"
	const embeddingID = "33333333333333333333333333333333"
	ensureDatasetTestMembership(t, tenantID, tenantID, "owner")
	ctx := withDatasetTestContext(t.Context(), tenantID, tenantID)

	type rerankCall struct {
		Model     string   `json:"model"`
		Documents []string `json:"documents"`
	}
	calls := make(chan rerankCall, 100)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":[1,0]}]}`)
		case strings.HasSuffix(r.URL.Path, "/rerank"):
			var call rerankCall
			if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			calls <- call
			_, _ = io.WriteString(w, `{"results":[{"index":1,"relevance_score":0.95},{"index":0,"relevance_score":0.3}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)

	for _, row := range []any{
		&entity.Tenant{ID: tenantID},
		&entity.TenantModelProvider{ID: "provider", ProviderName: "SILICONFLOW", UserID: tenantID, TenantID: tenantID},
		&entity.TenantModelInstance{ID: "instance", InstanceName: "local", ProviderID: "provider", APIKey: "test", Extra: fmt.Sprintf(`{"base_url":%q}`, provider.URL)},
		&entity.TenantModel{ID: defaultID, ModelName: "default-ranker", ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeRerank)},
		&entity.TenantModel{ID: overrideID, ModelName: "override-ranker", ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeRerank)},
		&entity.TenantModel{ID: embeddingID, ModelName: "embedding", ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeEmbedding)},
		&entity.Knowledgebase{ID: "kb", Name: "KB", TenantID: tenantID, UserID: tenantID, CreatedBy: tenantID, Permission: "me", EmbdID: embeddingID, Status: new("1")},
		&entity.Document{ID: "doc", KbID: "kb", UserID: tenantID, CreatedBy: tenantID, Status: new("1"), ParserConfig: entity.JSONMap{}},
		&entity.Search{ID: "saved-search", Name: "Saved search", TenantID: tenantID, CreatedBy: tenantID, Status: new("1"), SearchConfig: entity.JSONMap{"rerank_id": "", "rerank_candidates_count": 4}},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	grantDatasetTestResource(t, tenantID, "kb", "kb", tenantID, "owner")
	grantDatasetTestResource(t, tenantID, "doc", "doc", tenantID, "owner")
	grantDatasetTestResource(t, tenantID, "search", "saved-search", tenantID, "owner")

	eng := &rerankSearchEngine{}
	svc := NewDatasetService()
	svc.docEngine = eng
	for _, tc := range []struct {
		name, wantModel, wantChunk string
		ref, searchID              *string
		cap                        *int
		wantCount                  int
	}{
		{name: "no default", wantChunk: "chunk-0", wantCount: 64},
		{name: "omitted uses default", wantModel: "default-ranker", wantChunk: "chunk-1", wantCount: 64},
		{name: "explicit model and small cap", ref: new(overrideID), cap: new(3), wantModel: "override-ranker", wantChunk: "chunk-1", wantCount: 3},
		{name: "explicit empty disables default", ref: new(""), wantChunk: "chunk-0", wantCount: 64},
		{name: "saved empty disables default", searchID: new("saved-search"), wantChunk: "chunk-0", wantCount: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name != "no default" {
				if _, err := service.NewUserTenantService().SetModelSettings(ctx, &service.SetModelSettingsRequest{
					Raw: map[string]interface{}{"rerank_id": "default-ranker@local@SILICONFLOW"},
				}); err != nil {
					t.Fatal(err)
				}
			}
			result, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
				Question: "alpha", DatasetIDs: []string{"kb"}, PageSize: new(1), TopK: new(1024),
				VectorSimilarityWeight: new(1.0), RerankID: tc.ref, RerankCandidatesCount: tc.cap, SearchID: tc.searchID,
				IncludeCompiledChunks: new(false),
			})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case call := <-calls:
				if call.Model != tc.wantModel || len(call.Documents) != tc.wantCount {
					t.Fatalf("rerank provider got model %q with %d candidates; want %q with %d", call.Model, len(call.Documents), tc.wantModel, tc.wantCount)
				}
				t.Logf("rerank provider received %d candidates for %s", len(call.Documents), call.Model)
			default:
				if tc.wantModel != "" {
					t.Fatalf("rerank provider was not called; want model %q with %d candidates", tc.wantModel, tc.wantCount)
				}
			}
			if eng.topK != 1024 || eng.limit != tc.wantCount {
				t.Fatalf("engine got top_k=%d limit=%d; want top_k=1024 limit=%d", eng.topK, eng.limit, tc.wantCount)
			}
			if len(result.Chunks) != 1 || result.Chunks[0]["id"] != tc.wantChunk {
				t.Fatalf("got chunks %v; want %s", result.Chunks, tc.wantChunk)
			}
		})
	}
}

type rerankSearchEngine struct {
	fakeChatDocEngine
	topK, limit int
}

func (*rerankSearchEngine) GetType() string { return string(engine.EngineInfinity) }

func (e *rerankSearchEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.limit = req.Limit
	for _, expr := range req.MatchExprs {
		if dense, ok := expr.(*types.MatchDenseExpr); ok {
			e.topK = dense.TopN
		}
	}
	rows := make([]map[string]interface{}, req.Limit)
	for i := range rows {
		rows[i] = map[string]interface{}{"id": fmt.Sprintf("chunk-%d", i), "doc_id": "doc", "kb_id": "kb", "content_with_weight": fmt.Sprintf("alpha %d", i), "_score": 0.8}
	}
	return &types.SearchResult{Chunks: rows, Total: int64(len(rows))}, nil
}

func (*rerankSearchEngine) GetChunkIDs(rows []map[string]interface{}) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row["id"].(string))
	}
	return ids
}

func (*rerankSearchEngine) GetFields(rows []map[string]interface{}, fields []string) map[string]map[string]interface{} {
	result := make(map[string]map[string]interface{}, len(rows))
	for _, row := range rows {
		selected := make(map[string]interface{}, len(fields))
		for _, field := range fields {
			if value, ok := row[field]; ok {
				selected[field] = value
			}
		}
		result[row["id"].(string)] = selected
	}
	return result
}
