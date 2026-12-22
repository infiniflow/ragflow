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

package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"
)

func TestIsMessageDocumentNotFound(t *testing.T) {
	if !isMessageDocumentNotFound(fmt.Errorf("wrapped: %w", enginetypes.ErrDocumentNotFound)) {
		t.Fatal("expected wrapped document-not-found error to be recognized")
	}

	if isMessageDocumentNotFound(errors.New("index does not exist")) {
		t.Fatal("expected unrelated backend error to remain a server error")
	}
}

func TestMemoryIndexNameMatchesPythonPrefix(t *testing.T) {
	t.Setenv(common.EnvESIndexPrefix, "")
	if got := MemoryIndexName("tenant-1"); got != "memory_tenant-1" {
		t.Fatalf("MemoryIndexName() = %q", got)
	}
	t.Setenv(common.EnvESIndexPrefix, "legacy")
	if got := MemoryIndexName("tenant-1"); got != "memory_legacy_tenant-1" {
		t.Fatalf("MemoryIndexName() with prefix = %q", got)
	}
}

// The FusionExpr weight slots are [text, vector], and keywords_similarity_weight is the
// text weight, so it belongs in slot 0. The earlier implementation emitted the pair
// reversed, which handed every memory search the inverse of the requested hybrid
// balance. The weights below are asymmetric on purpose: an even split cannot tell the
// two orders apart.
func TestMemoryFusionWeightsPutTheKeywordWeightInTheTextSlot(t *testing.T) {
	for _, keywordsSimilarityWeight := range []float64{0.7, 0.9, 0.2} {
		weights := memoryFusionWeights(keywordsSimilarityWeight)
		parts := strings.Split(weights, ",")
		if len(parts) != 2 {
			t.Fatalf("memoryFusionWeights(%v) = %q, want two comma-separated weights", keywordsSimilarityWeight, weights)
		}

		textWeight, err := strconv.ParseFloat(parts[0], 64)
		if err != nil {
			t.Fatalf("text weight %q: %v", parts[0], err)
		}
		vectorWeight, err := strconv.ParseFloat(parts[1], 64)
		if err != nil {
			t.Fatalf("vector weight %q: %v", parts[1], err)
		}

		// Compared with a tolerance, not for equality: the slot each weight lands in is
		// the invariant, and %.2f is as valid a rendering here as %.6g.
		if math.Abs(textWeight-keywordsSimilarityWeight) > 1e-9 {
			t.Fatalf("text weight = %v, want %v (from %q)", textWeight, keywordsSimilarityWeight, weights)
		}
		if math.Abs(vectorWeight-(1-keywordsSimilarityWeight)) > 1e-9 {
			t.Fatalf("vector weight = %v, want %v (from %q)", vectorWeight, 1-keywordsSimilarityWeight, weights)
		}
	}
}

// The slot test above deliberately accepts any numeric rendering, so nothing there
// would notice a quiet return to %g. This pins the other half: the strings below are
// the :g-formatted values for the same inputs, so a regression that reintroduces
// 0.30000000000000004 on the Go side turns this red. 0.1234567 is here because it is
// the case that actually exercises the six-digit rounding.
func TestMemoryFusionWeightsMatchesPythonFormatting(t *testing.T) {
	for _, testCase := range []struct {
		keywordsSimilarityWeight float64
		want                     string
	}{
		{keywordsSimilarityWeight: 0.7, want: "0.7,0.3"},
		{keywordsSimilarityWeight: 0.9, want: "0.9,0.1"},
		{keywordsSimilarityWeight: 0.1234567, want: "0.123457,0.876543"},
	} {
		if got := memoryFusionWeights(testCase.keywordsSimilarityWeight); got != testCase.want {
			t.Fatalf("memoryFusionWeights(%v) = %q, want %q", testCase.keywordsSimilarityWeight, got, testCase.want)
		}
	}
}

func TestValidateMemorySearchModels(t *testing.T) {
	firstTenantEmbeddingID := "tenant-embedding-1"
	secondTenantEmbeddingID := "tenant-embedding-2"
	if err := validateMemorySearchModels([]*entity.Memory{
		{ID: "memory-1", EmbdID: "embedding@provider", TenantEmbdID: &firstTenantEmbeddingID},
		{ID: "memory-2", EmbdID: "embedding@provider", TenantEmbdID: &secondTenantEmbeddingID},
	}); err != nil {
		t.Fatalf("same memory embedding model rejected: %v", err)
	}

	if err := validateMemorySearchModels([]*entity.Memory{
		{ID: "memory-1", EmbdID: "embedding-a@provider"},
		{ID: "memory-2", EmbdID: "embedding-b@provider"},
	}); err == nil {
		t.Fatal("different memory embedding models were accepted")
	}
}

func TestMemoryWithAccessReturnsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := ctx.Err()
	if _, gotErr := NewMemoryService(dao.DB, engine.Get()).memoryWithAccess(ctx, "memory-1", permission.OperationRead); !errors.Is(gotErr, err) {
		t.Fatalf("memoryWithAccess error = %v, want %v", gotErr, err)
	}
}

type memoryMessageDocEngine struct {
	fakeChatDocEngine
	engineType  string
	searchReq   *enginetypes.SearchRequest
	searchResp  *enginetypes.SearchResult
	updateCond  map[string]interface{}
	updateValue map[string]interface{}
	updateBase  string
	updateID    string
}

func (e *memoryMessageDocEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	return map[string]interface{}{"id": "present"}, nil
}
func (e *memoryMessageDocEngine) Search(ctx context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.searchReq = req
	if e.searchResp != nil {
		return e.searchResp, nil
	}
	return &enginetypes.SearchResult{}, nil
}

func (e *memoryMessageDocEngine) UpdateChunks(ctx context.Context, condition map[string]interface{}, newValue map[string]interface{}, baseName string, datasetID string) error {
	e.updateCond = condition
	e.updateValue = newValue
	e.updateBase = baseName
	e.updateID = datasetID
	return nil
}

func (e *memoryMessageDocEngine) FilterDocIdsByMetaPushdown(_ context.Context, _ *gorm.DB, _ []string, _ []map[string]interface{}, _ string) []string {
	return nil
}

func (e *memoryMessageDocEngine) GetType() string {
	if e.engineType != "" {
		return e.engineType
	}
	return "memory"
}

func setupMemoryMessageTestDB(t *testing.T) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.Memory{},
		&entity.User{},
		&entity.UserTenant{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.Task{},
		&entity.MemoryTask{},
		&entity.MemoryConsolidation{},
	); err != nil {
		t.Fatalf("failed to migrate memory test tables: %v", err)
	}

	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() {
		dao.DB = orig
	})
}

func TestListMemoryFiltersUsesAccessibleMemoryAggregates(t *testing.T) {
	setupMemoryMessageTestDB(t)
	if err := dao.DB.Create(&[]*entity.User{
		{ID: "user-1", Nickname: "Owner"},
		{ID: "user-2", Nickname: "Alpha"},
	}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	status := "1"
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "ut-1", UserID: "user-1", TenantID: "user-2", Role: "normal", InvitedBy: "user-2", Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed user tenant: %v", err)
	}
	for _, memory := range []*entity.Memory{
		{ID: "mem-1", Name: "one", TenantID: "user-1", MemoryType: dao.MemoryTypeRaw | dao.MemoryTypeFacts, StorageType: "table", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionMe), ForgettingPolicy: string(ForgettingPolicyFIFO)},
		{ID: "mem-2", Name: "two", TenantID: "user-1", MemoryType: dao.MemoryTypeRaw, StorageType: "graph", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionMe), ForgettingPolicy: string(ForgettingPolicyFIFO)},
		{ID: "mem-3", Name: "three", TenantID: "user-1", MemoryType: dao.MemoryTypeFacts, StorageType: "table", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionTeam), ForgettingPolicy: string(ForgettingPolicyFIFO)},
	} {
		if err := dao.DB.Create(memory).Error; err != nil {
			t.Fatalf("seed memory: %v", err)
		}
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	filters, err := NewMemoryService(dao.DB, engine.Get()).ListMemoryFilters(ctx)
	if err != nil {
		t.Fatalf("ListMemoryFilters: %v", err)
	}
	if filters.Total != 3 {
		t.Fatalf("unexpected owner aggregate: %+v", filters)
	}
	if got, want := filters.Filter.Owner, []MemoryFilterOption{
		{ID: "user-1", Label: "Owner", Count: 3},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("owner filter = %+v, want %+v", got, want)
	}
	if got, want := filters.Filter.MemoryType, []MemoryFilterOption{
		{ID: "raw", Label: "raw", Count: 2},
		{ID: "memory_facts", Label: "memory_facts", Count: 2},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("memory type filter = %+v, want %+v", got, want)
	}
	if got, want := filters.Filter.StorageType, []MemoryFilterOption{
		{ID: "table", Label: "table", Count: 2},
		{ID: "graph", Label: "graph", Count: 1},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("storage type filter = %+v, want %+v", got, want)
	}

	refreshed, err := NewMemoryService(dao.DB, engine.Get()).ListMemoryFilters(ctx)
	if err != nil {
		t.Fatalf("ListMemoryFilters refresh: %v", err)
	}
	if !reflect.DeepEqual(refreshed, filters) {
		t.Fatalf("refreshed filters = %+v, want %+v", refreshed, filters)
	}
}

func TestListMemoryFiltersKeepsCanonicalFacetOrder(t *testing.T) {
	setupMemoryMessageTestDB(t)
	if err := dao.DB.Create(&[]*entity.User{
		{ID: "user-1", Nickname: "Owner"},
		{ID: "user-2", Nickname: "Zeta"},
	}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	status := "1"
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "ut-1", UserID: "user-1", TenantID: "user-2", Role: "normal", InvitedBy: "user-2", Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed user tenant: %v", err)
	}
	oldest, middle, newest := int64(100), int64(200), int64(300)
	for _, memory := range []*entity.Memory{
		{ID: "mem-facts-oldest", Name: "facts oldest", TenantID: "user-1", MemoryType: dao.MemoryTypeRaw | dao.MemoryTypeFacts, StorageType: "graph", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionMe), ForgettingPolicy: string(ForgettingPolicyFIFO), BaseModel: entity.BaseModel{CreateTime: &oldest}},
		{ID: "mem-raw-middle", Name: "raw middle", TenantID: "user-1", MemoryType: dao.MemoryTypeRaw, StorageType: "alpha", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionMe), ForgettingPolicy: string(ForgettingPolicyFIFO), BaseModel: entity.BaseModel{CreateTime: &middle}},
		{ID: "mem-facts-newest", Name: "facts newest", TenantID: "user-1", MemoryType: dao.MemoryTypeRaw | dao.MemoryTypeFacts, StorageType: "table", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionMe), ForgettingPolicy: string(ForgettingPolicyFIFO), BaseModel: entity.BaseModel{CreateTime: &newest}},
		{ID: "mem-facts-shared", Name: "shared noncanonical storage", TenantID: "user-1", MemoryType: dao.MemoryTypeFacts, StorageType: "zeta", EmbdID: "embd", LLMID: "llm", Permissions: string(entity.TenantPermissionTeam), ForgettingPolicy: string(ForgettingPolicyFIFO), BaseModel: entity.BaseModel{CreateTime: &newest}},
	} {
		if err := dao.DB.Create(memory).Error; err != nil {
			t.Fatalf("seed memory: %v", err)
		}
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	filters, err := NewMemoryService(dao.DB, engine.Get()).ListMemoryFilters(ctx)
	if err != nil {
		t.Fatalf("ListMemoryFilters: %v", err)
	}
	if got, want := filters.Filter.Owner, []MemoryFilterOption{
		{ID: "user-1", Label: "Owner", Count: 4},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("owner filter = %+v, want %+v", got, want)
	}
	gotTypes := make([]string, 0, len(filters.Filter.MemoryType))
	for _, option := range filters.Filter.MemoryType {
		gotTypes = append(gotTypes, option.ID)
	}
	if want := []string{"raw", "memory_facts"}; !slices.Equal(gotTypes, want) {
		t.Fatalf("memory type facet order = %v, want %v", gotTypes, want)
	}
	gotStorage := make([]string, 0, len(filters.Filter.StorageType))
	for _, option := range filters.Filter.StorageType {
		gotStorage = append(gotStorage, option.ID)
	}
	if want := []string{"table", "graph", "alpha", "zeta"}; !slices.Equal(gotStorage, want) {
		t.Fatalf("storage type facet order = %v, want %v", gotStorage, want)
	}

	bumped := int64(400)
	if err := dao.DB.Model(&entity.Memory{ID: "mem-facts-newest"}).Update("update_time", bumped).Error; err != nil {
		t.Fatalf("bump update_time: %v", err)
	}
	refreshed, err := NewMemoryService(dao.DB, engine.Get()).ListMemoryFilters(ctx)
	if err != nil {
		t.Fatalf("ListMemoryFilters refresh: %v", err)
	}
	if !reflect.DeepEqual(refreshed, filters) {
		t.Fatalf("refreshed filters = %+v, want %+v", refreshed, filters)
	}
}

// TestForgetMessageKeepsCompanionFieldForNonOceanBaseEngines pins the
// forget_at companion column behavior for engines that store it as a plain
// nullable field.
func TestForgetMessageKeepsCompanionFieldForNonOceanBaseEngines(t *testing.T) {
	setupMemoryMessageTestDB(t)

	// Pin the clock to a fixed instant in a fixed non-UTC location so the
	// server-local assertions below hold on any host, including UTC CI
	// runners.
	pinned := time.Date(2026, 8, 20, 10, 5, 0, 0, time.FixedZone("UTC+8", 8*3600))
	pinMemoryNow(t, pinned)

	if err := dao.DB.Create(&entity.Memory{
		ID:          "memory-1",
		Name:        "Test memory",
		TenantID:    "user-1",
		MemoryType:  dao.MemoryTypeRaw,
		StorageType: "table",
		EmbdID:      "embd",
		LLMID:       "llm",
		Permissions: string(entity.TenantPermissionMe),
		MemorySize:  MemorySizeLimit,
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}

	for _, test := range []struct {
		engineType            string
		wantForgetAtCompanion bool
	}{
		{engineType: "elasticsearch", wantForgetAtCompanion: true},
		{engineType: "infinity", wantForgetAtCompanion: true},
		{engineType: "oceanbase", wantForgetAtCompanion: false},
		{engineType: "seekdb", wantForgetAtCompanion: false},
		// Vastbase memory tables carry forget_at but no forget_at_flt column.
		{engineType: "vastbase", wantForgetAtCompanion: false},
	} {
		t.Run(test.engineType, func(t *testing.T) {
			docEngine := &memoryMessageDocEngine{engineType: test.engineType}
			service := NewMemoryService(dao.DB, engine.Get())
			service.docEngine = docEngine

			if err := service.ForgetMessage(serviceTestContext(t, "user-1", "user-1"), "memory-1", 42); err != nil {
				t.Fatalf("ForgetMessage() error = %v", err)
			}
			if docEngine.updateCond["id"] != "memory-1_42" {
				t.Fatalf("update condition = %#v", docEngine.updateCond)
			}
			if docEngine.updateBase != "memory_user-1" || docEngine.updateID != "memory-1" {
				t.Fatalf("update target = (%q, %q)", docEngine.updateBase, docEngine.updateID)
			}
			if forgetAt, ok := docEngine.updateValue["forget_at"].(string); !ok || forgetAt == "" {
				t.Fatalf("forget_at = %#v, want non-empty string", docEngine.updateValue["forget_at"])
			} else if want := "2026-08-20 10:05:00"; forgetAt != want {
				// forget_at must be the server-local wall clock, not a
				// UTC-shifted one (which would be "2026-08-20 02:05:00").
				t.Fatalf("forget_at = %q, want server-local wall clock %q", forgetAt, want)
			}
			companion, hasCompanion := docEngine.updateValue["forget_at_flt"]
			if hasCompanion != test.wantForgetAtCompanion {
				t.Fatalf("forget_at_flt present = %t, want %t", hasCompanion, test.wantForgetAtCompanion)
			}
			if hasCompanion && companion != pinned.UnixMilli() {
				t.Fatalf("forget_at_flt = %v, want Unix milliseconds of the stamped instant %d", companion, pinned.UnixMilli())
			}
		})
	}
}

func TestUpdateMemoryManagerRequiresShareToChangePermissions(t *testing.T) {
	setupMemoryMessageTestDB(t)

	status := "1"
	if err := dao.DB.Create(&entity.Memory{
		ID:          "mem-team",
		Name:        "Shared memory",
		TenantID:    "owner-1",
		MemoryType:  dao.MemoryTypeRaw,
		StorageType: "table",
		EmbdID:      "embd",
		LLMID:       "llm",
		Permissions: string(entity.TenantPermissionTeam),
		MemorySize:  MemorySizeLimit,
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID:        "ut-team",
		UserID:    "member-1",
		TenantID:  "owner-1",
		Role:      "normal",
		InvitedBy: "owner-1",
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("seed user tenant: %v", err)
	}
	ctx := serviceTestContext(t, "member-1", "owner-1", "owner-1")
	grantServiceTestResource(t, "owner-1", "memory", "mem-team", "member-1", testResourcePermissionRead|testResourcePermissionWrite|permission.ResourcePermissionManage)

	svc := NewMemoryService(dao.DB, engine.Get())
	samePermission := " TEAM "
	if _, err := svc.UpdateMemory(ctx, "mem-team", &UpdateMemoryRequest{
		Description: sptr("member edit"),
		Permissions: &samePermission,
	}); err != nil {
		t.Fatalf("UpdateMemory same permission error = %v", err)
	}

	nextPermission := "me"
	_, err := svc.UpdateMemory(ctx, "mem-team", &UpdateMemoryRequest{
		Permissions: &nextPermission,
	})
	if serviceTestShareEnabled() && err != nil {
		t.Fatalf("UpdateMemory permission change error = %v", err)
	}
	if !serviceTestShareEnabled() && err == nil {
		t.Fatal("UpdateMemory permission change error = nil, want error")
	}
}

func TestListMemoriesUsesAuthoritativeModelIDForDisplayName(t *testing.T) {
	setupMemoryMessageTestDB(t)

	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "Owner"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelProvider{
		ID:           "provider-1",
		ProviderName: "OpenAI",
		TenantID:     "user-1",
	}).Error; err != nil {
		t.Fatalf("seed provider: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelInstance{
		ID:           "instance-1",
		InstanceName: "default",
		ProviderID:   "provider-1",
		APIKey:       "test-key",
	}).Error; err != nil {
		t.Fatalf("seed instance: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModel{
		ID:         "tenant-llm-1",
		ModelName:  "gpt-4o",
		ProviderID: "provider-1",
		InstanceID: "instance-1",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
	}).Error; err != nil {
		t.Fatalf("seed chat model: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModel{
		ID:         "tenant-embd-1",
		ModelName:  "text-embedding-3-small",
		ProviderID: "provider-1",
		InstanceID: "instance-1",
		ModelType:  int(entity.ModelTypeEmbedding),
		Status:     "active",
	}).Error; err != nil {
		t.Fatalf("seed embedding model: %v", err)
	}

	if err := dao.DB.Create(&entity.Memory{
		ID:               "mem-with-tenant-models",
		Name:             "With tenant models",
		TenantID:         "user-1",
		MemoryType:       dao.MemoryTypeRaw,
		StorageType:      "table",
		LLMID:            "tenant-llm-1",
		EmbdID:           "tenant-embd-1",
		Permissions:      string(TenantPermissionMe),
		ForgettingPolicy: string(ForgettingPolicyFIFO),
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	resp, err := NewMemoryService(dao.DB, engine.Get()).ListMemories(ctx, []string{"user-1"}, nil, "", "", 1, 10, "", 0)
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if resp.TotalCount != 1 || len(resp.MemoryList) != 1 {
		t.Fatalf("ListMemories returned total=%d len=%d, want 1", resp.TotalCount, len(resp.MemoryList))
	}
	memory := resp.MemoryList[0]
	if got, want := memory["llm_id"], "gpt-4o@default@OpenAI"; got != want {
		t.Fatalf("llm_id = %v, want %v", got, want)
	}
	if got, want := memory["embd_id"], "text-embedding-3-small@default@OpenAI"; got != want {
		t.Fatalf("embd_id = %v, want %v", got, want)
	}
}

func TestListMemoriesFallsBackToRawModelIDWithoutTenantModelID(t *testing.T) {
	setupMemoryMessageTestDB(t)

	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "Owner"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := dao.DB.Create(&entity.Memory{
		ID:               "mem-without-tenant-models",
		Name:             "Without tenant models",
		TenantID:         "user-1",
		MemoryType:       dao.MemoryTypeRaw,
		StorageType:      "table",
		LLMID:            "raw-llm",
		EmbdID:           "raw-embd",
		Permissions:      string(TenantPermissionMe),
		ForgettingPolicy: string(ForgettingPolicyFIFO),
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	resp, err := NewMemoryService(dao.DB, engine.Get()).ListMemories(ctx, []string{"user-1"}, nil, "", "", 1, 10, "", 0)
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if resp.TotalCount != 1 || len(resp.MemoryList) != 1 {
		t.Fatalf("ListMemories returned total=%d len=%d, want 1", resp.TotalCount, len(resp.MemoryList))
	}
	memory := resp.MemoryList[0]
	if got, want := memory["llm_id"], "raw-llm"; got != want {
		t.Fatalf("llm_id = %v, want %v", got, want)
	}
	if got, want := memory["embd_id"], "raw-embd"; got != want {
		t.Fatalf("embd_id = %v, want %v", got, want)
	}
}

// Filtering by owner_ids does not bypass the memory permission scope.
func TestListMemoriesOwnerFilterDoesNotBypassPermissions(t *testing.T) {
	setupMemoryMessageTestDB(t)

	for _, u := range []*entity.User{
		{ID: "user-1", Nickname: "Caller"},
		{ID: "owner-2", Nickname: "Foreign owner"},
	} {
		if err := dao.DB.Create(u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	if err := dao.DB.Create(&entity.Memory{
		ID:               "mem-foreign-team",
		Name:             "Foreign team memory",
		UserID:           "owner-2",
		TenantID:         "tenant-2",
		MemoryType:       dao.MemoryTypeRaw,
		StorageType:      "table",
		EmbdID:           "embd",
		LLMID:            "llm",
		Permissions:      string(TenantPermissionTeam),
		ForgettingPolicy: string(ForgettingPolicyFIFO),
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}

	resp, err := NewMemoryService(dao.DB, engine.Get()).ListMemories(serviceTestContext(t, "user-1", "user-1"), []string{"owner-2"}, nil, "", "", 1, 10, "", 0)
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if resp.TotalCount != 0 || len(resp.MemoryList) != 0 {
		t.Fatalf("foreign tenant filter must return no memories, got total=%d list=%v", resp.TotalCount, resp.MemoryList)
	}
}

// The owner_ids filter is a resource-owner user ID filter, independent of the
// tenant boundary used by permission checks.
func TestListMemoriesFiltersByResourceOwnerUserID(t *testing.T) {
	setupMemoryMessageTestDB(t)

	for _, u := range []*entity.User{
		{ID: "user-1", Nickname: "Caller"},
		{ID: "owner-2", Nickname: "Joined owner"},
		{ID: "owner-3", Nickname: "Foreign owner"},
	} {
		if err := dao.DB.Create(u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID:       "ut-user-1-tenant-2",
		UserID:   "user-1",
		TenantID: "tenant-2",
		Role:     "normal",
		Status:   sptr("1"),
	}).Error; err != nil {
		t.Fatalf("seed user_tenant: %v", err)
	}
	for _, m := range []*entity.Memory{
		{
			ID:               "mem-joined-team",
			Name:             "Joined team memory",
			UserID:           "owner-2",
			TenantID:         "tenant-2",
			MemoryType:       dao.MemoryTypeRaw,
			StorageType:      "table",
			EmbdID:           "embd",
			LLMID:            "llm",
			Permissions:      string(TenantPermissionTeam),
			ForgettingPolicy: string(ForgettingPolicyFIFO),
		},
		{
			ID:               "mem-foreign-team",
			Name:             "Foreign team memory",
			UserID:           "owner-3",
			TenantID:         "tenant-3",
			MemoryType:       dao.MemoryTypeRaw,
			StorageType:      "table",
			EmbdID:           "embd",
			LLMID:            "llm",
			Permissions:      string(TenantPermissionTeam),
			ForgettingPolicy: string(ForgettingPolicyFIFO),
		},
	} {
		if err := dao.DB.Create(m).Error; err != nil {
			t.Fatalf("seed memory %s: %v", m.ID, err)
		}
	}

	ctx := serviceTestContext(t, "user-1", "tenant-2", "tenant-2")
	grantServiceTestResource(t, "tenant-2", "memory", "mem-joined-team", "user-1", testResourcePermissionRead)

	resp, err := NewMemoryService(dao.DB, engine.Get()).ListMemories(ctx, []string{"owner-2"}, nil, "", "", 1, 10, "", 0)
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if resp.TotalCount != 1 || len(resp.MemoryList) != 1 || resp.MemoryList[0]["id"] != "mem-joined-team" {
		t.Fatalf("owner_ids must return only the matching owner, got total=%d list=%v", resp.TotalCount, resp.MemoryList)
	}

	resp, err = NewMemoryService(dao.DB, engine.Get()).ListMemories(ctx, []string{"owner-2", "owner-3"}, nil, "", "", 1, 10, "", 0)
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if resp.TotalCount != 1 || len(resp.MemoryList) != 1 || resp.MemoryList[0]["id"] != "mem-joined-team" {
		t.Fatalf("mixed owner filter must retain only accessible matching owners, got total=%d list=%v", resp.TotalCount, resp.MemoryList)
	}
}

func seedMemoryMessages(t *testing.T) {
	t.Helper()

	memories := []*entity.Memory{
		{
			ID:               "mem-owned",
			Name:             "Owned",
			TenantID:         "user-1",
			MemoryType:       dao.MemoryTypeRaw,
			StorageType:      "table",
			EmbdID:           "embd-1",
			LLMID:            "llm-1",
			Permissions:      string(TenantPermissionMe),
			ForgettingPolicy: string(ForgettingPolicyFIFO),
		},
		{
			ID:               "mem-other",
			Name:             "Other",
			TenantID:         "user-2",
			MemoryType:       dao.MemoryTypeRaw,
			StorageType:      "table",
			EmbdID:           "embd-2",
			LLMID:            "llm-2",
			Permissions:      string(TenantPermissionMe),
			ForgettingPolicy: string(ForgettingPolicyFIFO),
		},
	}
	for _, memory := range memories {
		if err := dao.DB.Create(memory).Error; err != nil {
			t.Fatalf("seed memory %s: %v", memory.ID, err)
		}
	}
}

func TestSaveAgentMessageChecksMemoryAccess(t *testing.T) {
	setupMemoryMessageTestDB(t)

	if err := dao.DB.Create(&entity.Memory{
		ID:               "mem-owned",
		Name:             "Owned",
		TenantID:         "user-1",
		MemoryType:       dao.MemoryTypeRaw,
		StorageType:      "table",
		EmbdID:           "embd-1",
		LLMID:            "llm-1",
		Permissions:      string(TenantPermissionMe),
		ForgettingPolicy: string(ForgettingPolicyFIFO),
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}

	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB}
	msg := MemoryMessage{
		AgentID:       "agent-1",
		SessionID:     "session-1",
		UserInput:     "hi",
		AgentResponse: "hello",
	}

	ok, detail, err := svc.AddMessage(t.Context(), []string{"mem-owned"}, msg)
	if ok || !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("AddMessage with empty current user = (%v, %q, %v), want unauthenticated error", ok, detail, err)
	}

	ok, detail, err = svc.saveAgentMessage(serviceTestContext(t, "user-2", "user-2"), []string{"mem-owned"}, msg)
	if err != nil {
		t.Fatalf("saveAgentMessage as outsider: %v", err)
	}
	if ok || detail != "Memory not found." {
		t.Fatalf("saveAgentMessage as outsider = (%v, %q), want hidden memory not found", ok, detail)
	}

	ok, detail, err = svc.saveAgentMessage(serviceTestContext(t, "user-1", "user-1"), []string{"mem-owned"}, msg)
	if err != nil {
		t.Fatalf("saveAgentMessage as owner: %v", err)
	}
	if ok {
		t.Fatal("saveAgentMessage as owner unexpectedly succeeded without a message store")
	}
	if !strings.Contains(detail, "message store is not initialized") {
		t.Fatalf("saveAgentMessage as owner detail = %q, want message-store failure after memory lookup", detail)
	}
	var work entity.MemoryTask
	if err := dao.DB.Where("memory_id = ?", "mem-owned").Take(&work).Error; err != nil || work.State != entity.MemoryTaskStateFailed || work.AttemptCount != 0 {
		t.Fatalf("failed raw write %+v %v", work, err)
	}
}

func TestGetMessagesFiltersAccessibleMemoryAndBuildsRecentSearch(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)

	docEngine := &memoryMessageDocEngine{
		engineType: "infinity",
		searchResp: &enginetypes.SearchResult{
			Total: 1,
			Chunks: []map[string]interface{}{
				{
					"message_id":   int64(12),
					"message_type": "raw",
					"memory_id":    "mem-owned",
					"user_id":      "user-1",
					"agent_id":     "agent-1",
					"session_id":   "session-1",
					"valid_at":     float64(123),
					"status":       1,
					"content":      "hello",
					"extra":        "should be dropped",
				},
			},
		},
	}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: docEngine}

	got, code, err := svc.GetMessages(serviceTestContext(t, "user-1", "user-1"), []string{"mem-owned", "mem-other"}, "agent-1", "session-1", 3)
	if err != nil {
		t.Fatalf("GetMessages error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}
	if len(got) != 1 || got[0]["content"] != "hello" {
		t.Fatalf("unexpected messages: %+v", got)
	}
	if _, ok := got[0]["extra"]; ok {
		t.Fatalf("unexpected non-selected field in response: %+v", got[0])
	}

	req := docEngine.searchReq
	if req == nil {
		t.Fatal("expected doc engine search request")
	}
	// The per-memory index name gains a `_<memoryID>` suffix on infinity
	// (see memorySearchIndexNames). The service now reads the engine type from
	// the injected doc engine rather than the process-global engine type, so
	// derive the expectation from the injected docEngine's type.
	wantIndexName := "memory_user-1"
	if docEngine.GetType() == "infinity" {
		wantIndexName = "memory_user-1_mem-owned"
	}
	if !reflect.DeepEqual(req.IndexNames, []string{wantIndexName}) {
		t.Fatalf("IndexNames = %v, want [%s]", req.IndexNames, wantIndexName)
	}
	if len(req.KbIDs) != 0 {
		t.Fatalf("KbIDs = %v, want empty for memory message search", req.KbIDs)
	}
	if !reflect.DeepEqual(req.Filter["memory_id"], []string{"mem-owned"}) {
		t.Fatalf("memory_id filter = %v, want [mem-owned]", req.Filter["memory_id"])
	}
	if req.Filter["agent_id"] != "agent-1" || req.Filter["session_id"] != "session-1" {
		t.Fatalf("unexpected filter: %+v", req.Filter)
	}
	if req.Limit != 3 {
		t.Fatalf("Limit = %d, want 3", req.Limit)
	}
	if req.OrderBy == nil || len(req.OrderBy.Fields) != 1 || req.OrderBy.Fields[0].Field != "valid_at" || req.OrderBy.Fields[0].Type != enginetypes.SortDesc {
		t.Fatalf("unexpected order by: %+v", req.OrderBy)
	}
	// The recent feed carries what a user or the agent said, plus the forgotten
	// exclusion. Topic rows and transcript chunks are derived: the transcript
	// re-renders turns the raw row already holds, so leaving it in listed the
	// same conversation twice (test/api/memory_messages_api_test.go caught it).
	exclusions, ok := req.Filter["must_not"].([]interface{})
	if !ok || len(exclusions) != 2 {
		t.Fatalf("must_not = %#v, want two exclusions", req.Filter["must_not"])
	}
	if forget, ok := exclusions[0].(map[string]interface{}); !ok || forget["exists"] != "forget_at" {
		t.Fatalf("first exclusion = %#v, want exists forget_at", exclusions[0])
	}
	derived, ok := exclusions[1].(map[string]interface{})
	if !ok {
		t.Fatalf("second exclusion = %#v", exclusions[1])
	}
	if types, ok := derived["message_type"].([]string); !ok || !reflect.DeepEqual(types, []string{
		memoryTopicsMessageType, memoryTranscriptMessageType,
	}) {
		t.Fatalf("second exclusion = %#v, want the topic and transcript types", derived)
	}
}

func TestSearchMessageFiltersAccessibleMemoryAndDefaultsStatus(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)

	docEngine := &memoryMessageDocEngine{
		searchResp: &enginetypes.SearchResult{
			Total: 1,
			Chunks: []map[string]interface{}{
				{
					"message_id":   int64(13),
					"message_type": "raw",
					"memory_id":    "mem-owned",
					"user_id":      "user-1",
					"agent_id":     "agent-1",
					"session_id":   "session-1",
					"valid_at":     int64(456),
					"status":       1,
					"content":      "matched",
				},
			},
		},
	}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: docEngine}
	filter := map[string]interface{}{
		"memory_id":  []string{"mem-owned", "mem-other"},
		"agent_id":   "agent-1",
		"session_id": "session-1",
		"user_id":    "user-1",
	}
	params := map[string]interface{}{
		"query":                      "",
		"similarity_threshold":       0.2,
		"keywords_similarity_weight": 0.7,
		"top_n":                      5,
	}

	got, code, err := svc.SearchMessage(serviceTestContext(t, "user-1", "user-1"), filter, params)
	if err != nil {
		t.Fatalf("SearchMessage error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}
	if len(got) != 1 || got[0]["content"] != "matched" {
		t.Fatalf("unexpected search result: %+v", got)
	}

	req := docEngine.searchReq
	if req == nil {
		t.Fatal("expected doc engine search request")
	}
	if !reflect.DeepEqual(req.Filter["memory_id"], []string{"mem-owned"}) {
		t.Fatalf("memory_id filter = %v, want [mem-owned]", req.Filter["memory_id"])
	}
	if req.Filter["status"] != 1 {
		t.Fatalf("status filter = %v, want 1", req.Filter["status"])
	}
	if req.Filter["agent_id"] != "agent-1" || req.Filter["session_id"] != "session-1" || req.Filter["user_id"] != "user-1" {
		t.Fatalf("unexpected filter: %+v", req.Filter)
	}
	if len(req.MatchExprs) != 0 {
		t.Fatalf("empty query should not build match expressions, got %+v", req.MatchExprs)
	}
	if req.Limit != 5 {
		t.Fatalf("Limit = %d, want 5", req.Limit)
	}
	// Two independent exclusions: forgotten messages, and the derived rows a
	// recall that named no message type must not answer with (graph scaffolding,
	// the session topic sequence and the transcript chunks). They stay separate elements because
	// must_not negates a condition as a whole.
	exclusions, ok := req.Filter["must_not"].([]interface{})
	if !ok || len(exclusions) != 2 {
		t.Fatalf("must_not = %#v, want two exclusions", req.Filter["must_not"])
	}
	if forget, ok := exclusions[0].(map[string]interface{}); !ok || forget["exists"] != "forget_at" {
		t.Fatalf("first exclusion = %#v, want exists forget_at", exclusions[0])
	}
	if derived, ok := exclusions[1].(map[string]interface{}); !ok {
		t.Fatalf("second exclusion = %#v", exclusions[1])
	} else if types, ok := derived["message_type"].([]string); !ok || !reflect.DeepEqual(types, []string{
		memoryEntityMessageType, memoryLinkMessageType, memoryTopicsMessageType, memoryTranscriptMessageType,
	}) {
		t.Fatalf("second exclusion = %#v, want the derived row types", derived)
	}
}

// TestSearchMessageKeepsForgottenExclusionWithTypedRecall covers the recall that
// names a message type: the scaffolding exclusion no longer applies, but the
// forgotten-message exclusion must survive on its own.
func TestSearchMessageKeepsForgottenExclusionWithTypedRecall(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)

	docEngine := &memoryMessageDocEngine{searchResp: &enginetypes.SearchResult{}}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: docEngine}
	filter := map[string]interface{}{
		"memory_id":    []string{"mem-owned"},
		"message_type": "raw",
	}
	params := map[string]interface{}{"query": "", "top_n": 5, "similarity_threshold": 0.2, "keywords_similarity_weight": 0.7}
	if _, code, err := svc.SearchMessage(serviceTestContext(t, "user-1", "user-1"), filter, params); err != nil {
		t.Fatalf("SearchMessage error: %v", err)
	} else if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	req := docEngine.searchReq
	if req == nil {
		t.Fatal("expected doc engine search request")
	}
	if !reflect.DeepEqual(req.Filter["message_type"], []string{"raw"}) {
		t.Fatalf("message_type filter = %#v, want [raw]", req.Filter["message_type"])
	}
	exclusions, ok := req.Filter["must_not"].([]interface{})
	if !ok || len(exclusions) != 1 {
		t.Fatalf("must_not = %#v, want the forgotten exclusion only", req.Filter["must_not"])
	}
	if forget, ok := exclusions[0].(map[string]interface{}); !ok || forget["exists"] != "forget_at" {
		t.Fatalf("exclusion = %#v, want exists forget_at", exclusions[0])
	}
}

func TestUpdateMessageUpdatesStatusByMessageDocID(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)

	docEngine := &memoryMessageDocEngine{}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: docEngine}

	ok, err := svc.UpdateMessageStatus(serviceTestContext(t, "user-1", "user-1"), "mem-owned", 42, true)
	if err != nil {
		t.Fatalf("UpdateMessage error: %v", err)
	}
	if !ok {
		t.Fatal("UpdateMessage returned false")
	}
	if docEngine.updateBase != "memory_user-1" {
		t.Fatalf("baseName = %q, want memory_user-1", docEngine.updateBase)
	}
	if docEngine.updateID != "mem-owned" {
		t.Fatalf("datasetID = %q, want mem-owned", docEngine.updateID)
	}
	if docEngine.updateCond["id"] != "mem-owned_42" {
		t.Fatalf("condition = %+v, want id mem-owned_42", docEngine.updateCond)
	}
	if docEngine.updateValue["status"] != 1 {
		t.Fatalf("status update = %+v, want status 1", docEngine.updateValue)
	}
}

type missingMessageEngine struct {
	memoryMessageDocEngine
	getErr error
}

func (e *missingMessageEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	return nil, e.getErr
}
func TestUpdateMessageRejectsMissingAndFailedReads(t *testing.T) {
	for _, readErr := range []error{nil, enginetypes.ErrDocumentNotFound, errors.New("database unavailable")} {
		setupMemoryMessageTestDB(t)
		seedMemoryMessages(t)
		e := &missingMessageEngine{getErr: readErr}
		svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: e}
		ok, err := svc.UpdateMessageStatus(serviceTestContext(t, "user-1", "user-1"), "mem-owned", 42, true)
		if ok || err == nil || e.updateCond != nil {
			t.Fatalf("ok=%v error=%v update=%v", ok, err, e.updateCond)
		}
		var missing *ResourceNotFoundError
		if readErr != nil && !errors.Is(readErr, enginetypes.ErrDocumentNotFound) {
			if !errors.Is(err, readErr) {
				t.Fatal(err)
			}
		} else if !errors.As(err, &missing) {
			t.Fatalf("expected missing, got%v", err)
		}
	}
}

func TestMemorySearchRejectsInvalidSimilarityBeforeStorage(t *testing.T) {
	for _, field := range []string{"similarity_threshold", "keywords_similarity_weight"} {
		for _, value := range []interface{}{-0.1, 1.1, "invalid", math.NaN(), math.Inf(1), nil} {
			_, code, err := (&MemoryService{}).SearchMessage(t.Context(), nil, map[string]interface{}{field: value})
			if code != common.CodeArgumentError || err == nil {
				t.Fatalf("%s=%v code=%v err=%v", field, value, code, err)
			}
		}
	}
}

// The engine query behind the extract list only sorts by valid_at, so facts
// sharing a second-granularity valid_at — the common case, since extraction
// stamps them with the conversation time — come back in storage order, which
// reshuffles whenever a document is rewritten (e.g. an enable/disable toggle).
// This pins the ported Python fix (PR #21246): each message's extracts are
// re-ordered in place by the combined key (valid_at desc, message_id asc).
func TestSortMemoryExtractMessagesOrdersByValidAtThenMessageID(t *testing.T) {
	t.Run("newest valid_at first, ties broken by message_id ascending", func(t *testing.T) {
		extracts := []map[string]interface{}{
			{"id": "extract-1", "message_id": 12, "valid_at": "2026-08-12 10:00:00"},
			{"id": "extract-2", "message_id": 13, "valid_at": "2026-08-13 09:00:00"},
			{"id": "extract-3", "message_id": 11, "valid_at": "2026-08-12 10:00:00"},
		}
		sortMemoryExtractMessages(extracts)
		want := []string{"extract-2", "extract-3", "extract-1"}
		for i, id := range want {
			if extracts[i]["id"] != id {
				t.Fatalf("position %d = %v, want %s (full order: %v)", i, extracts[i]["id"], id, ids(extracts))
			}
		}
	})

	t.Run("string ids compare numerically and missing valid_at sorts oldest", func(t *testing.T) {
		// Infinity returns message_id as a string; a lexicographic tie-break
		// would order "10" before "9". valid_at can be missing entirely; its
		// empty key must lose to every real timestamp.
		extracts := []map[string]interface{}{
			{"id": "a", "message_id": "10", "valid_at": "2026-08-12 10:00:00"},
			{"id": "b", "message_id": "9", "valid_at": "2026-08-12 10:00:00"},
			{"id": "c", "message_id": "11", "valid_at": "2026-08-12 10:00:00"},
			{"id": "d", "message_id": "12"},
		}
		sortMemoryExtractMessages(extracts)
		want := []string{"b", "a", "c", "d"}
		for i, id := range want {
			if extracts[i]["id"] != id {
				t.Fatalf("position %d = %v, want %s (full order: %v)", i, extracts[i]["id"], id, ids(extracts))
			}
		}
	})

	t.Run("groups sort independently", func(t *testing.T) {
		first := []map[string]interface{}{
			{"id": "first-old", "message_id": 2, "valid_at": "2026-08-01 00:00:00"},
			{"id": "first-new", "message_id": 3, "valid_at": "2026-08-02 00:00:00"},
		}
		second := []map[string]interface{}{
			{"id": "second-old", "message_id": 5, "valid_at": "2026-08-05 00:00:00"},
			{"id": "second-new", "message_id": 6, "valid_at": "2026-08-06 00:00:00"},
		}
		sortMemoryExtractMessages(first)
		sortMemoryExtractMessages(second)
		if ids(first)[0] != "first-new" || ids(second)[0] != "second-new" {
			t.Fatalf("groups interfered: first=%v second=%v", ids(first), ids(second))
		}
	})
}

func ids(extracts []map[string]interface{}) []string {
	out := make([]string, 0, len(extracts))
	for _, extract := range extracts {
		out = append(out, fmt.Sprint(extract["id"]))
	}
	return out
}

// TestMemoryDerivedTypeRequested pins the filter that keeps a derived-row read
// off the recall path: asking for topic rows must not run four-arm fusion, while
// asking for facts must.
func TestMemoryDerivedTypeRequested(t *testing.T) {
	if !memoryDerivedTypeRequested([]string{memoryTopicsMessageType}) {
		t.Fatal("topics is a derived type and must bypass recall")
	}
	if !memoryDerivedTypeRequested([]string{"memory_facts", memoryTranscriptMessageType}) {
		t.Fatal("mixed facts + transcript must bypass recall")
	}
	if !memoryDerivedTypeRequested([]string{memoryEntityMessageType}) || !memoryDerivedTypeRequested([]string{memoryLinkMessageType}) {
		t.Fatal("entity and link must bypass recall")
	}
	if memoryDerivedTypeRequested([]string{"memory_facts", "raw"}) {
		t.Fatal("facts + raw must still use the recall arms")
	}
	if memoryDerivedTypeRequested(nil) {
		t.Fatal("no requested type is not a derived request")
	}
}
