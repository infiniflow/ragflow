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
	"fmt"
	"testing"

	"ragflow/internal/entity"

	"github.com/google/go-cmp/cmp"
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
	text := func(value string) *string { return &value }
	create := func(model any) {
		t.Helper()
		if err := db.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&entity.Knowledgebase{ID: "dataset", UserID: userID, TenantID: userID, CreatedBy: userID, BaseModel: at(50),
		Name: "Dataset", Description: text("Recent dataset"), Avatar: text("dataset.png")})
	create(&entity.Memory{ID: "memory", UserID: userID, TenantID: userID, BaseModel: at(40),
		Name: "Memory", Description: text("Recent memory"), Avatar: text("memory.png")})
	create(&entity.Chat{
		ID: "chat", UserID: userID, TenantID: userID, Status: &valid, BaseModel: at(30),
		Name: text("Chat"), Description: text("Recent chat"), Icon: text("chat.png"),
		LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{},
	})
	create(&entity.Search{
		ID: "search", UserID: userID, TenantID: userID, CreatedBy: userID,
		Status: &valid, SearchConfig: entity.JSONMap{}, BaseModel: at(20),
		Name: "Search", Description: text("Recent search"), Avatar: text("search.png"),
	})
	create(&entity.UserCanvas{ID: "agent", UserID: userID, BaseModel: at(20),
		Title: text("Agent"), Description: text("Recent agent"), Avatar: text("agent.png")})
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
		{ID: "dataset", Type: "dataset", Name: text("Dataset"), Description: text("Recent dataset"), Avatar: text("dataset.png"), UpdateTime: 50},
		{ID: "memory", Type: "memory", Name: text("Memory"), Description: text("Recent memory"), Avatar: text("memory.png"), UpdateTime: 40},
		{ID: "chat", Type: "chat", Name: text("Chat"), Description: text("Recent chat"), Avatar: text("chat.png"), UpdateTime: 30},
		{ID: "agent", Type: "agent", Name: text("Agent"), Description: text("Recent agent"), Avatar: text("agent.png"), UpdateTime: 20},
		{ID: "search", Type: "search", Name: text("Search"), Description: text("Recent search"), Avatar: text("search.png"), UpdateTime: 20},
		{ID: "memory-12", Type: "memory", Name: text(""), UpdateTime: 12},
		{ID: "memory-11", Type: "memory", Name: text(""), UpdateTime: 11},
		{ID: "memory-10", Type: "memory", Name: text(""), UpdateTime: 10},
		{ID: "memory-09", Type: "memory", Name: text(""), UpdateTime: 9},
		{ID: "memory-08", Type: "memory", Name: text(""), UpdateTime: 8},
	}
	if diff := cmp.Diff(want, apps); diff != "" {
		t.Fatalf("recent apps (-want +got): %s", diff)
	}
}
