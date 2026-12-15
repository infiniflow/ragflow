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

package chunk

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/dataset"
)

func TestSearchAppCrossLanguages(t *testing.T) {
	t.Run("same tenant", func(t *testing.T) {
		testSearchAppCrossLanguages(t, "team", "team")
	})
	if common.GetRAGFlowType() != common.EnterpriseEdition {
		t.Run("cross tenant", func(t *testing.T) {
			testSearchAppCrossLanguages(t, "dataset-team", "member")
		})
	}
}

func testSearchAppCrossLanguages(t *testing.T, datasetTenantID, userID string) {
	t.Helper()
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", datasetTenantID)
	insertChunkTestDoc(t, "doc", "kb")
	if datasetTenantID != "team" {
		insertChunkTestUserTenant(t, "team", "team")
		insertChunkTestUserTenant(t, userID, datasetTenantID)
		insertChunkTestUserTenant(t, userID, "team")
		insertChunkTestUserTenant(t, userID, userID)
	}
	ctx := chunkTestContext(t, userID, userID)

	// Only the search app's tenant has a translation model.
	prompts := make(chan string, 1)
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "translator" || len(body.Messages) != 2 {
			t.Errorf("unexpected translation request: %+v, %v", body, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case prompts <- body.Messages[1].Content:
		default:
			t.Error("unexpected duplicate translation")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"What is\r\nRAG?\n===\nWas ist\nRAG?"}}]}`)
	}))
	defer llm.Close()
	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", UserID: userID, CreatedBy: userID, Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": " team-model ", "cross_languages": []any{" English ", nil, " ", 42, "German"}}}
	for _, row := range []any{
		app,
		&entity.TenantModelProvider{ID: "provider", UserID: "team", TenantID: "team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance", ProviderID: "provider", InstanceName: "local", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, llm.URL)},
		&entity.TenantModel{ID: "team-model", ProviderID: "provider", InstanceID: "instance", ModelName: "translator", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	checkTranslation := func(t *testing.T, want string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
			t.Fatalf("expected retrieval to reach the unconfigured embedding model, got %v", err)
		}
		select {
		case prompt := <-prompts:
			prompt = strings.ReplaceAll(prompt, "\r\n", "\n")
			if want == "" || !strings.Contains(prompt, "example\n===\n"+want+"\n") {
				t.Errorf("unexpected translation prompt: %q", prompt)
			}
		default:
			if want != "" {
				t.Fatalf("missing translation into %s", want)
			}
		}
	}
	t.Run("summary", func(t *testing.T) {
		opts := service.BuildAskStreamOptions(app.ID, app.SearchConfig)
		if !slices.Equal(opts.CrossLanguages, []string{"English", "German"}) {
			t.Fatalf("unexpected summary languages: %v", opts.CrossLanguages)
		}
		_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
			Question: "example", Datasets: []string{"kb"}, SearchID: &opts.SearchID, CrossLanguages: opts.CrossLanguages,
		})
		checkTranslation(t, "English, German", err)
	})
	saveConfig := func(t *testing.T, chatID string, languages any) {
		t.Helper()
		config := entity.JSONMap{"chat_id": chatID, "cross_languages": languages}
		if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).Update("search_config", config).Error; err != nil {
			t.Fatal(err)
		}
	}
	saved := app.SearchConfig["cross_languages"]
	for _, tc := range []struct {
		name       string
		configured any
		requested  []string
		want       string
	}{
		{"saved languages", saved, nil, "English, German"},
		{"blank request", saved, []string{" "}, "English, German"},
		{"explicit languages", saved, []string{" French ", ""}, "French"},
		{"empty saved list", []string{}, []string{"French"}, "French"},
		{"disabled", []string{}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveConfig(t, " team-model ", tc.configured)
			t.Run("dataset", func(t *testing.T) {
				_, err := dataset.NewDatasetService().SearchDatasets(ctx, &service.SearchDatasetsRequest{
					Question: "example", DatasetIDs: []string{"kb"}, SearchID: &app.ID, CrossLanguages: tc.requested,
				})
				checkTranslation(t, tc.want, err)
			})
			t.Run("searchbot", func(t *testing.T) {
				_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
					Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID, CrossLanguages: tc.requested,
				})
				checkTranslation(t, tc.want, err)
			})
		})
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", userID, "team").
		Update("tenant_llm_id", "team-model").Error; err != nil {
		t.Fatal(err)
	}
	if datasetTenantID == "team" {
		t.Run("direct dataset search uses dataset default", func(t *testing.T) {
			_, err := dataset.NewDatasetService().SearchDatasets(ctx, &service.SearchDatasetsRequest{
				Question: "example", DatasetIDs: []string{"kb"}, CrossLanguages: []string{"French"},
			})
			checkTranslation(t, "French", err)
		})
		t.Run("direct chunk retrieval uses dataset default", func(t *testing.T) {
			_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
				Question: "example", Datasets: []string{"kb"}, CrossLanguages: []string{"French"},
			})
			checkTranslation(t, "French", err)
		})
	}
	for _, tc := range []struct{ name, chatID, want string }{
		{"tenant default", "", "English, German"},
		{"stale model", "missing-model", "English, German"},
		{"missing group", "gp-0123456789abcdef0123456789abcdef", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveConfig(t, tc.chatID, saved)
			_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
				Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID,
			})
			checkTranslation(t, tc.want, err)
		})
	}
	if datasetTenantID == app.TenantID {
		t.Run("multiline translations", func(t *testing.T) {
			got, err := service.CrossLanguages(ctx, app.TenantID, "team-model", "What is RAG?", []string{"English", "German"})
			if err != nil {
				t.Fatal(err)
			}
			if got != "What is RAG?\nWas ist RAG?" {
				t.Errorf("unexpected translated question: %q", got)
			}
		})
	}
}

func TestRetrievalTestResolvesSavedRerankerInSearchTenant(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", "dataset-team")
	insertChunkTestUserTenant(t, "team", "team")
	insertChunkTestUserTenant(t, "member", "dataset-team")
	insertChunkTestUserTenant(t, "member", "team")
	insertChunkTestUserTenant(t, "member", "member")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb").
		Update("embd_id", "BAAI/bge-large-en-v1.5@embed@Builtin").Error; err != nil {
		t.Fatal(err)
	}
	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", CreatedBy: "member", Status: &valid,
		SearchConfig: entity.JSONMap{"tenant_rerank_id": " team-model "}}
	for _, row := range []any{
		app,
		&entity.TenantModelProvider{ID: "team-provider", UserID: "team", TenantID: "team", ProviderName: "Xinference"},
		&entity.TenantModelInstance{ID: "team-instance", ProviderID: "team-provider", InstanceName: "local", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "team-model", ProviderID: "team-provider", InstanceID: "team-instance", ModelName: "test-reranker", ModelType: int(entity.ModelTypeRerank), Status: "active"},
		&entity.TenantModel{ID: "other-team-model", ProviderID: "team-provider", InstanceID: "team-instance", ModelName: "other-reranker", ModelType: int(entity.ModelTypeRerank), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	chunkTestContext(t, "member", "team")
	chunkTestContext(t, "member", "dataset-team")
	ctx := chunkTestContext(t, "member", "member")
	svc := &ChunkService{kbDAO: dao.NewKnowledgebaseDAO(), searchService: service.NewSearchService()}
	// Page 2 is rejected after resolving the reranker and before querying the index.
	req := &service.RetrievalTestRequest{Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID, Page: intPtr(2)}
	_, err := svc.RetrievalTest(ctx, req)
	if common.GetRAGFlowType() == common.EnterpriseEdition {
		if !errors.Is(err, permission.ErrResourceNotFound) {
			t.Errorf("retrieval with a dataset outside the active tenant returned %v, want resource not found", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "Pagination is not supported when rerank_mdl is specified") {
		t.Errorf("saved reranker returned %v, want rerank pagination error", err)
	}

	opts := service.BuildAskStreamOptions(app.ID, app.SearchConfig)
	req.TenantRerankID = opts.TenantRerankID
	if _, err := svc.RetrievalTest(ctx, req); err == nil || !strings.Contains(err.Error(), "Pagination is not supported when rerank_mdl is specified") {
		t.Errorf("saved reranker forwarded by Ask returned %v, want rerank pagination error", err)
	}

	otherModel := "other-team-model"
	req.TenantRerankID = &otherModel
	if _, err := svc.RetrievalTest(ctx, req); err == nil || !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Errorf("explicit model override returned %v, want active tenant ownership error", err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func intPtr(v int) *int { return &v }

// TestResolveSearchbotRetrievalParams_EndpointDefaults: no request value and
// no saved config leaves the endpoint defaults.
func TestResolveSearchbotRetrievalParams_EndpointDefaults(t *testing.T) {
	threshold, weight, topK := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, nil)
	if threshold != 0.0 {
		t.Errorf("similarityThreshold = %v, want 0.0", threshold)
	}
	if weight != 0.3 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.3", weight)
	}
	if topK != 1024 {
		t.Errorf("topK = %d, want 1024", topK)
	}
}

// TestResolveSearchbotRetrievalParams_RequestWins: a request value beats the
// saved config and the endpoint default.
func TestResolveSearchbotRetrievalParams_RequestWins(t *testing.T) {
	req := &service.RetrievalTestRequest{
		SimilarityThreshold:    floatPtr(0.5),
		VectorSimilarityWeight: floatPtr(0.8),
		TopK:                   intPtr(100),
	}
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.1,
		"vector_similarity_weight": 0.9,
		"top_k":                    50,
	}
	threshold, weight, topK := resolveSearchbotRetrievalParams(req, searchConfig)
	if threshold != 0.5 {
		t.Errorf("similarityThreshold = %v, want 0.5", threshold)
	}
	if weight != 0.8 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.8", weight)
	}
	if topK != 100 {
		t.Errorf("topK = %d, want 100", topK)
	}
}

// TestResolveSearchbotRetrievalParams_SavedConfigFallback: an omitted request
// value falls back to the saved config.
func TestResolveSearchbotRetrievalParams_SavedConfigFallback(t *testing.T) {
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.2,
		"vector_similarity_weight": 0.7,
		"top_k":                    200,
	}
	threshold, weight, topK := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, searchConfig)
	if threshold != 0.2 {
		t.Errorf("similarityThreshold = %v, want 0.2 from search_config", threshold)
	}
	if weight != 0.7 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.7 from search_config", weight)
	}
	if topK != 200 {
		t.Errorf("topK = %d, want 200 from search_config", topK)
	}
}

// TestResolveSearchbotRetrievalParams_KeywordsWeightConfig: a config carrying
// only keywords_similarity_weight drives vector as 1 - keywords.
func TestResolveSearchbotRetrievalParams_KeywordsWeightConfig(t *testing.T) {
	searchConfig := map[string]interface{}{"keywords_similarity_weight": 0.7}
	_, weight, _ := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, searchConfig)
	if math.Abs(weight-0.3) > 1e-9 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.3 (1 - 0.7)", weight)
	}
}

// TestResolveSearchbotRetrievalParams_ExplicitZeroWins: an explicit zero
// overrides the saved config — it is how a caller disables the threshold floor
// or selects a zero vector weight. Only a nil pointer means "omitted".
func TestResolveSearchbotRetrievalParams_ExplicitZeroWins(t *testing.T) {
	req := &service.RetrievalTestRequest{
		SimilarityThreshold:    floatPtr(0),
		VectorSimilarityWeight: floatPtr(0),
		TopK:                   intPtr(0),
	}
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.15,
		"vector_similarity_weight": 0.6,
		"top_k":                    300,
	}
	threshold, weight, topK := resolveSearchbotRetrievalParams(req, searchConfig)
	if threshold != 0 {
		t.Errorf("similarityThreshold = %v, want the explicit 0", threshold)
	}
	if weight != 0 {
		t.Errorf("vectorSimilarityWeight = %v, want the explicit 0", weight)
	}
	if topK != 0 {
		t.Errorf("topK = %d, want the explicit 0", topK)
	}
}

// TestResolveSearchbotRetrievalParams_PartialConfig: fields the saved config
// omits keep their endpoint defaults.
func TestResolveSearchbotRetrievalParams_PartialConfig(t *testing.T) {
	searchConfig := map[string]interface{}{"similarity_threshold": 0.4}
	threshold, weight, topK := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, searchConfig)
	if threshold != 0.4 {
		t.Errorf("similarityThreshold = %v, want 0.4 from search_config", threshold)
	}
	if weight != 0.3 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.3 default", weight)
	}
	if topK != 1024 {
		t.Errorf("topK = %d, want 1024 default", topK)
	}
}
