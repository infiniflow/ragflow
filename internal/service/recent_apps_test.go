package service

import (
	"fmt"
	"slices"
	"testing"

	"ragflow/internal/entity"
)

func TestListRecentApps(t *testing.T) {
	db := setupChatListTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Memory{}, &entity.Search{}, &entity.UserCanvas{}); err != nil {
		t.Fatal(err)
	}
	const userID = "user-1"
	ctx := serviceTestContext(t, userID, userID, "another-member")
	apps, err := ListRecentApps(ctx, db)
	if err != nil || apps == nil || len(apps) != 0 {
		t.Fatalf("empty list = %v, %v", apps, err)
	}

	at := func(timestamp int64) entity.BaseModel {
		created := int64(1)
		return entity.BaseModel{CreateTime: &created, UpdateTime: &timestamp}
	}
	valid, invalid := string(entity.StatusValid), string(entity.StatusInvalid)
	create := func(model any) {
		t.Helper()
		if err := db.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&entity.Knowledgebase{ID: "dataset", UserID: userID, TenantID: userID, CreatedBy: userID, BaseModel: at(50)})
	create(&entity.Memory{ID: "memory", UserID: userID, TenantID: userID, BaseModel: at(40)})
	create(&entity.Chat{
		ID: "chat", UserID: userID, TenantID: userID, Status: &valid, BaseModel: at(30),
		LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{},
	})
	create(&entity.Search{
		ID: "search", UserID: userID, TenantID: userID, CreatedBy: userID,
		Status: &valid, SearchConfig: entity.JSONMap{}, BaseModel: at(20),
	})
	create(&entity.UserCanvas{ID: "agent", UserID: userID, BaseModel: at(20)})
	create(&entity.UserCanvas{ID: "pipeline", UserID: userID, CanvasCategory: "dataflow_canvas", BaseModel: at(100)})
	create(&entity.Chat{
		ID: "deleted", UserID: userID, TenantID: userID, Status: &invalid, BaseModel: at(100),
		LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{},
	})
	create(&entity.Search{
		ID: "other-tenant", UserID: "outside-user", TenantID: "outside-tenant", CreatedBy: "outside-user",
		Status: &valid, SearchConfig: entity.JSONMap{}, BaseModel: at(100),
	})
	for i := 1; i <= 12; i++ {
		create(&entity.Memory{ID: fmt.Sprintf("memory-%02d", i), UserID: userID, TenantID: userID, BaseModel: at(int64(i))})
		create(&entity.Memory{ID: fmt.Sprintf("private-%02d", i), UserID: "another-member", TenantID: userID, BaseModel: at(100)})
	}
	if err := db.Model(&entity.UserCanvas{}).Where("id = ?", "agent").
		UpdateColumns(map[string]any{"update_time": nil, "create_time": 20}).Error; err != nil {
		t.Fatal(err)
	}

	apps, err = ListRecentApps(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	want := []RecentApp{
		{ID: "dataset", Type: "dataset"},
		{ID: "memory", Type: "memory"},
		{ID: "chat", Type: "chat"},
		{ID: "agent", Type: "agent"},
		{ID: "search", Type: "search"},
		{ID: "memory-12", Type: "memory"},
		{ID: "memory-11", Type: "memory"},
		{ID: "memory-10", Type: "memory"},
		{ID: "memory-09", Type: "memory"},
		{ID: "memory-08", Type: "memory"},
	}
	if !slices.Equal(apps, want) {
		t.Fatalf("recent apps = %v, want %v", apps, want)
	}
}
