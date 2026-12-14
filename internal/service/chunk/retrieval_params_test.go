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
	"errors"
	"math"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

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
