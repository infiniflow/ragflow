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

package dataset

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

func insertCreateDatasetTenant(t *testing.T, tenantID string) {
	t.Helper()
	var existing entity.Tenant
	if err := dao.DB.Where("id = ?", tenantID).First(&existing).Error; err != nil {
		tn := &entity.Tenant{
			ID:     tenantID,
			Status: sptr("1"),
		}
		if err := dao.DB.Create(tn).Error; err != nil {
			t.Fatalf("insert test tenant: %v", err)
		}
	}
	ensureDatasetTestMembership(t, tenantID, tenantID, "owner")
}

func testDatasetCreateService(t *testing.T) *DatasetService {
	t.Helper()
	return &DatasetService{
		kbDAO:        dao.NewKnowledgebaseDAO(),
		documentDAO:  dao.NewDocumentDAO(),
		connectorDAO: dao.NewConnectorDAO(),
		tenantDAO:    dao.NewTenantDAO(),
	}
}

func iptr(i int) *int { return &i }

func TestDatasetWritesRejectRetiredBuiltinParser(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	insertDatasetUpdateKB(t, "existing-dataset", "tenant-1", "Existing dataset")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	t.Run("create", func(t *testing.T) {
		_, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
			Name: "unsupported-parser", ParserID: sptr("knowledge_graph"), ParseType: iptr(1),
		})
		if err == nil || code != common.CodeDataError {
			t.Fatalf("CreateDataset() code=%v, err=%v; want parser validation error", code, err)
		}
		var count int64
		if err := db.Model(&entity.Knowledgebase{}).Where("name = ?", "unsupported-parser").Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("unsupported dataset persisted: count=%d, err=%v", count, err)
		}
	})

	t.Run("update", func(t *testing.T) {
		_, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, "existing-dataset", service.UpdateDatasetRequest{
			ParserID: sptr("knowledge_graph"), ParseType: iptr(1),
		})
		if err == nil || code != common.CodeDataError {
			t.Fatalf("UpdateDataset() code=%v, err=%v; want parser validation error", code, err)
		}
		persisted, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "existing-dataset")
		if err != nil || persisted == nil || persisted.ParserID != string(entity.ParserTypeNaive) {
			t.Fatalf("existing parser must remain unchanged: persisted=%v, err=%v", persisted, err)
		}
	})
}

func TestCreateDataset_NoComponentParams(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "naive"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-no-cp",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if result["parser_id"] != string(entity.ParserTypeGeneral) {
		t.Fatalf("expected canonical parser_id %q, got %#v", entity.ParserTypeGeneral, result["parser_id"])
	}
	if got, ok := result["keywords_similarity_weight"].(float64); !ok || math.Abs(got-0.7) > 1e-9 {
		t.Fatalf("keywords_similarity_weight = %#v, want 0.7", result["keywords_similarity_weight"])
	}
	if _, exists := result["vector_similarity_weight"]; exists {
		t.Fatal("response must not include vector_similarity_weight")
	}
}

func TestCreateDataset_EnrichmentBuiltins(t *testing.T) {
	for _, tc := range []struct {
		parserID    string
		extractorID string
	}{
		{"outline", "Extractor:DryRatsGive"},
		{"summary", "Extractor:SharpTaxisSay"},
		{"enriched", "Extractor:LazyCarpetsKiss"},
	} {
		t.Run(tc.parserID, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertCreateDatasetTenant(t, "tenant-1")
			seedCreateDatasetDefaultChatModel(t, db, "tenant-1")
			ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

			result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
				Name:      "ds-" + tc.parserID,
				ParserID:  &tc.parserID,
				ParseType: iptr(1),
			})
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("CreateDataset: code=%d err=%v", code, err)
			}
			if result["parser_id"] != tc.parserID {
				t.Fatalf("parser_id = %#v, want %s", result["parser_id"], tc.parserID)
			}
			var saved entity.Knowledgebase
			if err := db.Take(&saved, "id = ?", result["id"]).Error; err != nil {
				t.Fatalf("read dataset: %v", err)
			}
			if saved.ParserID != tc.parserID {
				t.Fatalf("stored parser_id = %v, want %s", saved.ParserID, tc.parserID)
			}
			extractor, ok := saved.ParserConfig[tc.extractorID].(map[string]any)
			if !ok {
				t.Fatalf("stored parser_config lost Extractor %s", tc.extractorID)
			}
			if extractor["llm_id"] != "llm-default" {
				t.Errorf("Extractor model = %#v, want llm-default", extractor["llm_id"])
			}
			summary, _ := extractor["summary"].(map[string]any)
			prompt, _ := summary["system_prompt"].(string)
			if summary["enabled"] != true || prompt == "" {
				t.Errorf("stored summary config lost its enabled state or prompt: %#v", summary)
			}
			if tc.parserID == "enriched" {
				metadata, _ := extractor["metadata"].(map[string]any)
				keywords, _ := extractor["keywords"].(map[string]any)
				questions, _ := extractor["questions"].(map[string]any)
				if metadata["enabled"] != true || keywords["top_n"] != float64(5) || questions["top_n"] != float64(3) {
					t.Errorf("stored enrichment settings changed: %#v", extractor)
				}
			}
		})
	}
}

func TestCreateDataset_DefaultsParentChildConfig(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")

	result, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"), &service.CreateDatasetRequest{
		Name:         "ds-default-parent-child",
		ParserID:     sptr("general"),
		ParseType:    iptr(1),
		ParserConfig: map[string]interface{}{},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset err=%v code=%d", err, code)
	}

	config, ok := result["parser_config"].(entity.JSONMap)
	if !ok {
		t.Fatalf("parser_config type = %T, want entity.JSONMap", result["parser_config"])
	}
	chunker := findChunkerNodeInTest(t, map[string]interface{}(config))
	parentChild, ok := chunker["parent_child"].(map[string]interface{})
	if !ok {
		t.Fatalf("chunker parent_child = %#v, want default map", chunker["parent_child"])
	}
	if parentChild["use_parent_child"] != false || parentChild["children_delimiter"] != "\n" {
		t.Fatalf("parent_child = %#v, want disabled defaults", parentChild)
	}
}

// findChunkerNodeInTest returns the first chunker component params from a
// parser_config (the component-scoped home of the parent_child setting).
func findChunkerNodeInTest(t *testing.T, config map[string]interface{}) map[string]interface{} {
	t.Helper()
	for cpnID, raw := range config {
		lower := strings.ToLower(cpnID)
		if strings.HasPrefix(lower, "generalchunker:") || strings.HasPrefix(lower, "tokenchunker:") {
			if params, ok := raw.(map[string]interface{}); ok {
				return params
			}
		}
	}
	t.Fatalf("no chunker node found in parser_config: %#v", config)
	return nil
}

func TestCreateDataset_RequiresParseTypeWhenParserIDIsProvided(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")

	parserID := "qa"
	_, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"), &service.CreateDatasetRequest{
		Name:     "ds-parser-only",
		ParserID: &parserID,
	})
	if err == nil || code != common.CodeDataError || err.Error() != "parse_type is required" {
		t.Fatalf("CreateDataset = (code=%d, err=%v), want data error for missing parse_type", code, err)
	}
}
func TestCreateDataset_ComponentParamsPopulated(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	seedCreateDatasetDefaultChatModel(t, db, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-with-cp",
		ParserID:     &chunkMethod,
		ParserConfig: map[string]interface{}{},
		ParseType:    &parseType,
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	parserConfig, ok := result["parser_config"].(entity.JSONMap)
	if !ok || len(parserConfig) == 0 {
		t.Fatal("expected non-empty parser_config for general pipeline")
	}
	extractor, ok := parserConfig["Extractor:AutoExtractDefault"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected extractor component params, got %#v", parserConfig["Extractor:AutoExtractDefault"])
	}
	if extractor["llm_id"] != "llm-default" {
		t.Fatalf("extractor llm_id = %#v, want llm-default", extractor["llm_id"])
	}
}

func TestCreateDatasetRejectsAnUnknownTimePrecision(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	parseType := 1
	_, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-precision",
		ParserID:  sptr("general"),
		ParseType: &parseType,
		ParserConfig: map[string]any{"Extractor:AutoExtractDefault": map[string]any{"metadata": map[string]any{
			"metadata": []any{map[string]any{"key": "published", "type": "time", "time_precision": "week"}},
		}}},
	})
	if code != common.CodeDataError || err == nil {
		t.Fatalf("code=%v err=%v, want a data error", code, err)
	}
}

func TestValidateDeclaredTimePrecisionsChecksEveryExtractor(t *testing.T) {
	extractor := func(precision string) map[string]any {
		return map[string]any{"metadata": map[string]any{
			"built_in_metadata": []any{map[string]any{"key": "update_time", "type": "time", "time_precision": precision}},
		}}
	}
	empty := map[string]any{"metadata": map[string]any{}}
	if err := validateDeclaredTimePrecisions(map[string]any{"Extractor:A": empty, "Extractor:B": extractor("day")}); err != nil {
		t.Fatalf("a valid second extractor: %v", err)
	}
	for name, config := range map[string]map[string]any{
		"second extractor":         {"Extractor:A": empty, "Extractor:B": extractor("week")},
		"next to dataset metadata": {"metadata": map[string]any{}, "Extractor:A": extractor("week")},
	} {
		if err := validateDeclaredTimePrecisions(config); err == nil {
			t.Errorf("%s: want the unknown precision refused", name)
		}
	}
}

func seedCreateDatasetDefaultChatModel(t *testing.T, db *gorm.DB, tenantID string) {
	t.Helper()
	if err := db.Model(&entity.UserTenant{}).
		Where("user_id = ? AND tenant_id = ?", tenantID, tenantID).
		Update("llm_id", "llm-default").Error; err != nil {
		t.Fatalf("configure default chat model: %v", err)
	}
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "provider-default-chat", UserID: tenantID, TenantID: tenantID, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-default-chat", ProviderID: "provider-default-chat", InstanceName: "default", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "llm-default", ProviderID: "provider-default-chat", InstanceID: "instance-default-chat", ModelName: "gpt-4o", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed default chat model %T: %v", row, err)
		}
	}
}

// TestCreateDataset_ParentChildConfigReachesGeneralChunker verifies the public
// parent-child setting controls the component that actually performs the
// secondary split. Dropping this mapping silently leaves parent-child disabled.
func TestCreateDataset_ParentChildConfigReachesGeneralChunker(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")

	parserID := "general"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"), &service.CreateDatasetRequest{
		Name:      "ds-parent-child",
		ParserID:  &parserID,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			"GeneralChunker:SixApplesFall": map[string]interface{}{
				"parent_child": map[string]interface{}{
					"use_parent_child":   true,
					"children_delimiter": "|",
				},
			},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset err=%v code=%d", err, code)
	}
	config, ok := result["parser_config"].(entity.JSONMap)
	if !ok {
		t.Fatalf("parser_config type = %T, want entity.JSONMap", result["parser_config"])
	}
	chunker, ok := config["GeneralChunker:SixApplesFall"].(map[string]interface{})
	if !ok {
		t.Fatalf("general chunker params = %#v", config["GeneralChunker:SixApplesFall"])
	}
	if got, ok := chunker["children_delimiters"].([]interface{}); !ok || len(got) != 1 || got[0] != "|" {
		t.Fatalf("children_delimiters = %#v, want [\"|\"]", chunker["children_delimiters"])
	}
}

func TestCreateDataset_PreservesChunkerComponentOverrides(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")

	parserID := "general"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"), &service.CreateDatasetRequest{
		Name:      "ds-chunker-override",
		ParserID:  &parserID,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			"GeneralChunker:SixApplesFall": map[string]interface{}{
				"chunk_token_size": float64(256),
			},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset err=%v code=%d", err, code)
	}

	config, ok := result["parser_config"].(entity.JSONMap)
	if !ok {
		t.Fatalf("parser_config type = %T, want entity.JSONMap", result["parser_config"])
	}
	chunker, ok := config["GeneralChunker:SixApplesFall"].(map[string]interface{})
	if !ok {
		t.Fatalf("general chunker params = %#v", config["GeneralChunker:SixApplesFall"])
	}
	if got := chunker["chunk_token_size"]; got != float64(256) {
		t.Fatalf("chunk_token_size = %#v, want 256", got)
	}
}

func TestCreateDataset_ParseTypeBuiltinHasNoPipelineID(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	parseTypeBuiltin := 1
	chunkMethod := "naive"
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-parse-builtin",
		ParserID:  &chunkMethod,
		ParseType: &parseTypeBuiltin,
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if result["parser_id"] != string(entity.ParserTypeGeneral) {
		t.Fatalf("expected canonical parser_id %q, got %#v", entity.ParserTypeGeneral, result["parser_id"])
	}
	if v, ok := result["pipeline_id"]; ok && v != nil {
		t.Fatalf("expected pipeline_id to be nil for BuiltIn mode, got %#v", v)
	}
}

func TestCreateDataset_ParseTypePipelineIgnoresParserID(t *testing.T) {
	t.Skip("requires canvas seed data in test DB")
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	pipelineID := "0123456789abcdef0123456789abcdef"
	parseTypePipeline := 2
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:       "ds-parse-pipeline",
		PipelineID: &pipelineID,
		ParseType:  &parseTypePipeline,
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if v, ok := result["parser_id"]; !ok || v == nil {
	} else {
		t.Fatalf("expected parser_id to be empty for Pipeline mode, got %#v", v)
	}
}

func TestCreateDataset_ValidatesName(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	_, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{Name: "   "})
	if err == nil {
		t.Fatal("expected name validation error")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected data error code, got %d", code)
	}
	if err.Error() != "dataset name can't be empty" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCreateDataset_DedupesDuplicateName(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")

	if err := db.Create(&entity.Knowledgebase{
		ID:        "kb-1",
		TenantID:  "tenant-1",
		Name:      "Existing",
		ParserID:  "naive",
		CreatedBy: "tenant-1",
		Status:    sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("failed to create existing kb: %v", err)
	}

	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	// Mirror Python's duplicate_name: the create appends (1) instead of failing.
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "Existing",
		ParserID:  sptr("general"),
		ParseType: iptr(1),
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if result["name"] != "Existing(1)" {
		t.Fatalf("unexpected name: %v", result["name"])
	}
}

func TestCreateDataset_UsesActorAsCreatorAndTenantAsOwner(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ensureDatasetTestMembership(t, "member-1", "tenant-1", "normal")

	parserID := "general"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "member-1", "tenant-1"), &service.CreateDatasetRequest{
		Name:      "created-by-member",
		ParserID:  &parserID,
		ParseType: &parseType,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset err=%v code=%d", err, code)
	}

	var dataset entity.Knowledgebase
	if err := db.Where("id = ?", result["id"]).Take(&dataset).Error; err != nil {
		t.Fatalf("load created dataset: %v", err)
	}
	if dataset.TenantID != "tenant-1" {
		t.Fatalf("tenant_id = %q, want tenant-1", dataset.TenantID)
	}
	if dataset.CreatedBy != "member-1" {
		t.Fatalf("created_by = %q, want member-1", dataset.CreatedBy)
	}
}

func TestCreateDatasetRejectsUserWithoutTenantMembership(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")

	_, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "outsider", "tenant-1"), &service.CreateDatasetRequest{
		Name: "unauthorized-dataset",
	})
	if err == nil || code != common.CodeForbidden || err.Error() != "Permission denied" {
		t.Fatalf("CreateDataset = (code=%d, err=%v), want forbidden for missing tenant membership", code, err)
	}
}

func TestCreateDataset_RejectsInvalidEmbeddingModel(t *testing.T) {
	cases := []struct {
		name            string
		embeddingModel  string
		expectedMessage string
	}{
		{"empty", "", "embedding model identifier must follow <model_name>@<provider> format"},
		{"whitespace", " ", "embedding model identifier must follow <model_name>@<provider> format"},
		{"missing_at", "BAAI/bge-small-en-v1.5Builtin", "embedding model identifier must follow <model_name>@<provider> format"},
		{"empty_model_name", "@Builtin", "both model_name and provider must be non-empty strings"},
		{"empty_provider", "BAAI/bge-small-en-v1.5@", "both model_name and provider must be non-empty strings"},
		{"whitespace_model_name", " @Builtin", "both model_name and provider must be non-empty strings"},
		{"whitespace_provider", "BAAI/bge-small-en-v1.5@ ", "both model_name and provider must be non-empty strings"},
	}

	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertCreateDatasetTenant(t, "tenant-1")

			_, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
				Name:           "ds-embd-" + tc.name,
				ParserID:       sptr("general"),
				ParseType:      iptr(1),
				EmbeddingModel: &tc.embeddingModel,
			})
			if err == nil {
				t.Fatal("expected embedding model validation error")
			}
			if code != common.CodeDataError {
				t.Fatalf("expected data error code, got %d", code)
			}
			if err.Error() != tc.expectedMessage {
				t.Fatalf("unexpected error: got %q, want %q", err.Error(), tc.expectedMessage)
			}
		})
	}
}

func TestCreateDataset_ExplicitEmbeddingDoesNotResolveInvalidDefault(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	if err := db.Model(&entity.UserTenant{}).
		Where("user_id = ? AND tenant_id = ?", "tenant-1", "tenant-1").
		Updates(map[string]interface{}{"embd_id": "invalid-default", "tenant_embd_id": "missing-default"}).Error; err != nil {
		t.Fatalf("configure invalid default embedding: %v", err)
	}
	if err := db.Create(&entity.TenantModelProvider{
		ID: "provider-explicit", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI",
	}).Error; err != nil {
		t.Fatalf("create model provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID: "instance-explicit", ProviderID: "provider-explicit", InstanceName: "default", Status: "active", Extra: "{}",
	}).Error; err != nil {
		t.Fatalf("create model instance: %v", err)
	}
	if err := db.Create(&entity.TenantModel{
		ID: "model-explicit", ProviderID: "provider-explicit", InstanceID: "instance-explicit",
		ModelName: "embedding-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}",
	}).Error; err != nil {
		t.Fatalf("create embedding model: %v", err)
	}

	embeddingModel := "embedding-test@default@OpenAI"
	result, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"), &service.CreateDatasetRequest{
		Name: "explicit-embedding", ParserID: sptr("general"), ParseType: iptr(1), EmbeddingModel: &embeddingModel,
	})
	if err != nil {
		t.Fatalf("CreateDataset with explicit embedding = %v, want success", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("CreateDataset code = %d, want success", code)
	}
	if result["embedding_model"] != "model-explicit" {
		t.Fatalf("embedding_model = %#v, want authoritative tenant_model id %q", result["embedding_model"], "model-explicit")
	}
}

func TestCreateDataset_SetsExplicitLanguage(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	language := "  Chinese  "
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-language",
		Language:  &language,
		ParserID:  sptr("general"),
		ParseType: iptr(1),
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if result["language"] != "Chinese" {
		t.Fatalf("language = %#v, want %q", result["language"], "Chinese")
	}
}

func TestCreateDataset_OmittedLanguageKeepsDefault(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	// An omitted language must stay unset on the insert so the column default
	// applies, mirroring the Python service dropping a None language.
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-no-language",
		ParserID:  sptr("general"),
		ParseType: iptr(1),
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}

	var stored entity.Knowledgebase
	if err := db.Where("id = ?", result["id"]).First(&stored).Error; err != nil {
		t.Fatalf("load created dataset: %v", err)
	}
	if stored.Language == nil {
		t.Fatal("expected the column default to be applied, got NULL language")
	}
	if *stored.Language != "English" {
		t.Fatalf("language = %q, want the %q column default", *stored.Language, "English")
	}
}

func TestCreateDataset_RejectsBlankLanguage(t *testing.T) {
	for _, language := range []string{"", "   ", "\t"} {
		t.Run(fmt.Sprintf("%q", language), func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertCreateDatasetTenant(t, "tenant-1")

			_, code, err := testDatasetCreateService(t).CreateDataset(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"), &service.CreateDatasetRequest{
				Name:      "ds-blank-language",
				Language:  &language,
				ParserID:  sptr("general"),
				ParseType: iptr(1),
			})
			if err == nil {
				t.Fatal("expected language validation error")
			}
			if code != common.CodeDataError {
				t.Fatalf("expected data error code, got %d", code)
			}
			if err.Error() != "String should have at least 1 character" {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCreateDataset_LanguageLimitCountsCharacters(t *testing.T) {
	// pydantic's max_length counts characters, so a 32-character non-ASCII
	// language name is accepted even though it is 96 bytes long.
	atLimit := strings.Repeat("中", datasetLanguageLimit)
	overLimit := strings.Repeat("中", datasetLanguageLimit+1)

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-language-at-limit",
		Language:  &atLimit,
		ParserID:  sptr("general"),
		ParseType: iptr(1),
	})
	if err != nil {
		t.Fatalf("CreateDataset failed for a %d-character language: %v", datasetLanguageLimit, err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if result["language"] != atLimit {
		t.Fatalf("language = %#v, want %q", result["language"], atLimit)
	}

	_, code, err = testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-language-over-limit",
		Language:  &overLimit,
		ParserID:  sptr("general"),
		ParseType: iptr(1),
	})
	if err == nil {
		t.Fatal("expected language length validation error")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected data error code, got %d", code)
	}
	if err.Error() != "String should have at most 32 characters" {
		t.Fatalf("unexpected error: %v", err)
	}
}
