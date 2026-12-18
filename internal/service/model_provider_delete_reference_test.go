package service

import (
	"strings"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

func setupModelProviderReferenceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupModelProviderServiceTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatalf("failed to migrate knowledgebase table: %v", err)
	}
	return db
}

func seedEmbeddingModelForReferenceTest(t *testing.T, db *gorm.DB) *entity.TenantModel {
	t.Helper()
	model := &entity.TenantModel{
		ID:         "model-embedding",
		ProviderID: "provider-1",
		InstanceID: "instance-1",
		ModelName:  "bge-m3",
		ModelType:  int(entity.ModelTypeEmbedding),
		Status:     "active",
	}
	if err := db.Create(model).Error; err != nil {
		t.Fatalf("failed to seed embedding model: %v", err)
	}
	return model
}

func createReferenceKnowledgebase(t *testing.T, db *gorm.DB, id, name, embdID string, tenantEmbdID *string) {
	t.Helper()
	status := string(entity.StatusValid)
	kb := &entity.Knowledgebase{
		ID:           id,
		Name:         name,
		TenantID:     "user-1",
		UserID:       "user-1",
		CreatedBy:    "user-1",
		Permission:   "me",
		ParserID:     string(entity.ParserTypeGeneral),
		EmbdID:       embdID,
		TenantEmbdID: tenantEmbdID,
		Status:       &status,
		ParserConfig: entity.JSONMap{},
	}
	if err := db.Create(kb).Error; err != nil {
		t.Fatalf("failed to create knowledgebase %s: %v", id, err)
	}
}

func TestDeleteModelProviderRejectsKnowledgebaseModelReferences(t *testing.T) {
	db := setupModelProviderReferenceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	model := seedEmbeddingModelForReferenceTest(t, db)
	modelID := model.ID
	createReferenceKnowledgebase(t, db, "kb-direct", "Direct Reference", modelID, &modelID)

	errCode, err := NewModelProviderService().DeleteModelProvider(serviceTestContext(t, "user-1", "user-1"), "OpenAI")
	if err == nil {
		t.Fatalf("DeleteModelProvider() error = nil, want conflict for referenced model")
	}
	if errCode != common.CodeConflict {
		t.Fatalf("DeleteModelProvider() code = %v, want %v (err=%v)", errCode, common.CodeConflict, err)
	}
	for _, want := range []string{"kb-direct", "Direct Reference", "referenced by knowledge bases"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("DeleteModelProvider() error = %q, want substring %q", err.Error(), want)
		}
	}

	var providerCount, instanceCount, modelCount int64
	if err := db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider-1").Count(&providerCount).Error; err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Count(&instanceCount).Error; err != nil {
		t.Fatalf("count instances: %v", err)
	}
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", modelID).Count(&modelCount).Error; err != nil {
		t.Fatalf("count models: %v", err)
	}
	if providerCount != 1 || instanceCount != 1 || modelCount != 1 {
		t.Fatalf("referenced delete must keep provider/instance/model, got counts %d/%d/%d", providerCount, instanceCount, modelCount)
	}
}

func TestDropProviderInstancesRejectsKnowledgebaseModelReferences(t *testing.T) {
	db := setupModelProviderReferenceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedEmbeddingModelForReferenceTest(t, db)
	createReferenceKnowledgebase(t, db, "kb-legacy", "Legacy Reference", "bge-m3@default@OpenAI", nil)

	code, err := NewModelProviderService().DropProviderInstances(serviceTestContext(t, "user-1", "user-1"), "OpenAI", []string{"default"})
	if err == nil {
		t.Fatalf("DropProviderInstances() error = nil, want conflict for referenced instance")
	}
	if code != common.CodeConflict {
		t.Fatalf("DropProviderInstances() code = %v, want %v (err=%v)", code, common.CodeConflict, err)
	}
	if !strings.Contains(err.Error(), "kb-legacy") {
		t.Fatalf("DropProviderInstances() error = %q, want affected knowledgebase id", err.Error())
	}

	var instanceCount, modelCount int64
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Count(&instanceCount).Error; err != nil {
		t.Fatalf("count instances: %v", err)
	}
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", "instance-1").Count(&modelCount).Error; err != nil {
		t.Fatalf("count models: %v", err)
	}
	if instanceCount != 1 || modelCount != 2 {
		t.Fatalf("referenced instance delete must keep instance/models, got %d/%d", instanceCount, modelCount)
	}
}

func TestDropInstanceModelsRejectsKnowledgebaseModelReferences(t *testing.T) {
	db := setupModelProviderReferenceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	model := seedEmbeddingModelForReferenceTest(t, db)
	modelID := model.ID
	createReferenceKnowledgebase(t, db, "kb-drop-model", "Drop Model Reference", modelID, &modelID)

	code, err := NewModelProviderService().DropInstanceModels(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default", []string{"bge-m3"})
	if err == nil {
		t.Fatalf("DropInstanceModels() error = nil, want conflict for referenced model")
	}
	if code != common.CodeConflict {
		t.Fatalf("DropInstanceModels() code = %v, want %v (err=%v)", code, common.CodeConflict, err)
	}
	if !strings.Contains(err.Error(), "kb-drop-model") {
		t.Fatalf("DropInstanceModels() error = %q, want affected knowledgebase id", err.Error())
	}

	var got entity.TenantModel
	if err := db.Where("id = ?", modelID).First(&got).Error; err != nil {
		t.Fatalf("reload model: %v", err)
	}
	if got.Status != "active" {
		t.Fatalf("referenced model status = %q, want active", got.Status)
	}
}

func TestDeleteModelProviderAllowsUnreferencedModels(t *testing.T) {
	db := setupModelProviderReferenceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	seedEmbeddingModelForReferenceTest(t, db)
	createReferenceKnowledgebase(t, db, "kb-other", "Other Model", "other-model@default@OtherProvider", nil)

	code, err := NewModelProviderService().DeleteModelProvider(serviceTestContext(t, "user-1", "user-1"), "OpenAI")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("DeleteModelProvider() = (%v, %v), want success for unrelated knowledgebase reference", code, err)
	}
	var providerCount int64
	if err := db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider-1").Count(&providerCount).Error; err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if providerCount != 0 {
		t.Fatalf("provider count = %d, want provider deleted", providerCount)
	}
}
